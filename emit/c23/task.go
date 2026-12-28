package c23

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
	task "github.com/odvcencio/kuda/internal/taskwire"
)

// Preserve the dispatch table and treat each task entry as an additional root.
func taskDCE(m *ir.Module) *ir.Module {
	if len(m.Tasks) == 0 {
		return m.DCE(ir.TargetC23)
	}
	roots := []string{"main"}
	for _, fn := range m.Funcs {
		if fn.Pub || fn.ExportName != "" {
			roots = append(roots, fn.Name)
		}
	}
	for _, entry := range m.Tasks {
		roots = append(roots, entry.Name)
	}
	out := m.DCE(ir.TargetC23, roots...)
	out.Tasks, out.UsesDict, out.CodeDigest = m.Tasks, m.UsesDict, m.CodeDigest
	return out
}

func cBytes(p []byte) string {
	var b strings.Builder
	for _, n := range p {
		fmt.Fprintf(&b, "%d,", n)
	}
	return b.String()
}

func (e *emitter) emitTaskRuntime(b *strings.Builder) error {
	b.WriteString(`
#include <string.h>
static uint64_t kd_le(const uint8_t *p, unsigned n) {
    uint64_t v=0;
    for(unsigned i=0;i<n;i++) v|=(uint64_t)p[i]<<(8*i);
    return v;
}
static void kd_put_le(uint8_t *p,uint64_t v,unsigned n) {
    for(unsigned i=0;i<n;i++) p[i]=(uint8_t)(v>>(8*i));
}
static uint32_t kd_crc32c(const uint8_t *p,size_t n) {
    uint32_t c=~0u;
    while(n--) {
        c^=*p++;
        for(unsigned i=0;i<8;i++) c=(c>>1)^((0u-(c&1u))&0x82f63b78u);
    }
    return ~c;
}
`)
	if e.opts.Durable {
		for k := task.RunStarted; k <= task.RetryAuthorized; k++ {
			fmt.Fprintf(b, "enum { kd_j_%s = %d };\n", k, k)
		}
		b.WriteString(journalRuntime)
	}
	if len(e.mod.Tasks) == 0 {
		return nil
	}
	m, err := task.BuildManifest(e.mod)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "static const uint8_t kd_task_digest[32]={%s};\n", cBytes(m.CodeDigest[:]))
	b.WriteString("static const struct {uint32_t size;uint64_t mask,limits[7];} kd_tasks[]={\n")
	for _, t := range m.Entries {
		fmt.Fprintf(b, "{%d,%dULL,{", t.EnvSize, t.UsesMask)
		for _, v := range task.Slots(t.Budget) {
			fmt.Fprintf(b, "%dULL,", v)
		}
		b.WriteString("}},\n")
	}
	b.WriteString(`};
static int kd_kdt1_validate(const uint8_t *p,size_t n,uint64_t grants) {
    if(!p||n<152||n>65536||memcmp(p,"KDT1",4)||kd_le(p+4,4)!=0x980001||
       memcmp(p+8,kd_task_digest,32)||kd_le(p+44,4)||kd_le(p+144,4)!=n-152||
       kd_le(p+148,4)!=kd_crc32c(p,148)||!kd_le(p+64,8)||!kd_le(p+104,8)) return 0;
    uint32_t id=kd_le(p+40,4);
    if(!id||id>sizeof(kd_tasks)/sizeof(*kd_tasks)) return 0;
    const typeof(*kd_tasks) *t=&kd_tasks[id-1];
    for(unsigned i=0;i<7;i++) if(kd_le(p+56+8*i,8)>t->limits[i]) return 0;
    return t->size==n-152 && t->mask==kd_le(p+48,8) && !(t->mask & ~grants);
}
[[maybe_unused]] static int kd_kdt1_encode(uint8_t *p,size_t n,uint32_t id) {
    if(!p||!id||id>sizeof(kd_tasks)/sizeof(*kd_tasks)||n!=152+kd_tasks[id-1].size) return 0;
    memset(p,0,152);memcpy(p,"KDT1",4);kd_put_le(p+4,0x980001,4);
    memcpy(p+8,kd_task_digest,32);kd_put_le(p+40,id,4);
    kd_put_le(p+48,kd_tasks[id-1].mask,8);
    for(unsigned i=0;i<7;i++) kd_put_le(p+56+8*i,kd_tasks[id-1].limits[i],8);
    kd_put_le(p+144,n-152,4);kd_put_le(p+148,kd_crc32c(p,148),4);
    return 1;
}
[[maybe_unused]] static int kd_task_dispatch(const uint8_t *p,size_t n,uint64_t grants,void *out,size_t capacity) {
    if(!kd_kdt1_validate(p,n,grants)) return 0;
    (void)out;(void)capacity;
    switch(kd_le(p+40,4)){
`)
	for _, t := range m.Entries {
		fmt.Fprintf(b, "case %d:{ %s env={0}; if(sizeof(env)!=n-152)return 0; memcpy(&env,p+152,n-152);\n", t.FnTableID, e.cType(t.EnvType))
		name := e.funcCNames[t.Name]
		if name == "" {
			return fmt.Errorf("KD8105: missing C23 task entry %s", t.Name)
		}
		if t.RetType.Kind == ir.TypeVoid {
			fmt.Fprintf(b, "%s(env);", name)
		} else {
			fmt.Fprintf(b, "if(!out||capacity<sizeof(%s))return 0; %s result=%s(env);memcpy(out,&result,sizeof(result));", e.cType(t.RetType), e.cType(t.RetType), name)
		}
		b.WriteString("return 1;}\n")
	}
	b.WriteString("default:return 0;} }\n")
	return nil
}

func durableBoundary(name string) bool {
	group, _, _ := strings.Cut(strings.ReplaceAll(name, ".", "::"), "::")
	switch group {
	case "fs", "net", "clock", "p9", "plan9", "clunk":
		return name != "plan9::sandbox_self"
	}
	return false
}

// The journal uses only raw descriptors. Each payload is one bytes TLV.
// Frame arguments individually so adjacent strings cannot alias one another.
const journalRuntime = `
#include <stdlib.h>
#include <stdio.h>
#include <unistd.h>
#include <fcntl.h>
#include <errno.h>
#include <sys/file.h>
#include <sys/stat.h>
#include <pthread.h>
static int kd_j_fd=-1,kd_j_replay;
static uint8_t kd_j_run[16];
static uint64_t kd_j_seq;
static pthread_mutex_t kd_j_lock=PTHREAD_MUTEX_INITIALIZER;
typedef struct kd_count {uint8_t key[16]; uint64_t n;struct kd_count *next;} kd_count;
static kd_count *kd_counts;
typedef struct {uint8_t *p;size_t n,pos;uint8_t key[16];uint64_t occurrence;unsigned kind;} kd_buf;
typedef struct kd_event {kd_buf intent,result;struct kd_event *next;} kd_event;
static kd_event *kd_pending[1024];
static kd_event **kd_lookup(const uint8_t *key,uint64_t occurrence){
    kd_event **slot=&kd_pending[(kd_le(key,8)^occurrence)&1023];
    while(*slot && ((*slot)->intent.occurrence!=occurrence||memcmp((*slot)->intent.key,key,16)))
        slot=&(*slot)->next;
    return slot;
}
static void kd_j_bad(void){
    (void)write(2,"KD8101: replay divergence\n",26);
    _exit(81);
}
static void kd_j_io(void *p,size_t n,int writing){
    while(n){
        ssize_t k=writing?write(kd_j_fd,p,n):read(kd_j_fd,p,n);
        if(k<0&&errno==EINTR)continue;
        if(k<=0)kd_j_bad();
        n-=k;p=(uint8_t*)p+k;
    }
}
static void kd_add(kd_buf *b,const void *p,size_t n){
    if(kd_j_fd<0)return;
    if(n>16777205||b->n>16777205-n)kd_j_bad();
    b->p=realloc(b->p,b->n+4+n);
    if(!b->p)kd_j_bad();
    kd_put_le(b->p+b->n,n,4);
    if(n)memcpy(b->p+b->n+4,p,n);
    b->n+=4+n;
}
static void kd_take(kd_buf *b,void *p,size_t n){
    if(b->n-b->pos<4||kd_le(b->p+b->pos,4)!=n||n>b->n-b->pos-4)kd_j_bad();
    if(n)memcpy(p,b->p+b->pos+4,n);
    b->pos+=4+n;
}
static void kd_record(unsigned kind,kd_buf *b){
    size_t n=b->n+7,sz=(64+n+7)&~(size_t)7;
    uint8_t *p=calloc(1,sz);
    if(!p)kd_j_bad();
    memcpy(p,"KDJ1",4);p[4]=1;p[5]=kind;
    kd_put_le(p+8,++kd_j_seq,8);memcpy(p+16,kd_j_run,16);
    memcpy(p+32,b->key,16);kd_put_le(p+48,b->occurrence,8);
    kd_put_le(p+56,n,4);p[64]=1;p[66]=6;kd_put_le(p+67,b->n,4);
    if(b->n)memcpy(p+71,b->p,b->n);
    kd_put_le(p+60,kd_crc32c(p,64+n),4);
    kd_j_io(p,sz,1);if(fsync(kd_j_fd))kd_j_bad();free(p);
}
static kd_buf kd_read_record(void){
    uint8_t h[64];kd_j_io(h,64,0);
    size_t n=kd_le(h+56,4);
    if(memcmp(h,"KDJ1",4)||h[4]!=1||!h[5]||h[5]>kd_j_retry_authorized||kd_le(h+6,2)>15||
       kd_le(h+8,8)!=++kd_j_seq||n<7||n>16777216||memcmp(h+16,kd_j_run,16))kd_j_bad();
    size_t sz=(n+7)&~(size_t)7;
    uint8_t *p=malloc(64+sz);if(!p)kd_j_bad();
    memcpy(p,h,60);memset(p+60,0,4);kd_j_io(p+64,sz,0);
    if(kd_crc32c(p,n+64)!=kd_le(h+60,4)||kd_le(p+64,3)!=0x60001||kd_le(p+67,4)!=n-7)kd_j_bad();
    for(size_t i=n;i<sz;i++)if(p[64+i])kd_j_bad();
    memmove(p,p+71,n-7);
    kd_buf b={.p=p,.n=n-7,.occurrence=kd_le(h+48,8),.kind=h[5]};
    memcpy(b.key,h+32,16);return b;
}

// Results can arrive in a different order from their intents.
static void kd_index_journal(off_t size){
    while(lseek(kd_j_fd,0,SEEK_CUR)<size){
        kd_buf b=kd_read_record();
        kd_event **slot=kd_lookup(b.key,b.occurrence);
        if(b.kind==kd_j_node_started){
            if(*slot||!b.occurrence)kd_j_bad();
            *slot=calloc(1,sizeof(kd_event));if(!*slot)kd_j_bad();
            (*slot)->intent=b;
        }else if(b.kind==kd_j_effect_result||b.kind==kd_j_effect_reconciled){
            if(!*slot||(*slot)->result.p)kd_j_bad();
            (*slot)->result=b;
        }else if(b.kind==kd_j_run_completed){
            if(b.n||b.occurrence||kd_le(b.key,8)||kd_le(b.key+8,8)||lseek(kd_j_fd,0,SEEK_CUR)!=size)kd_j_bad();
            free(b.p);return;
        }else kd_j_bad();
    }
    kd_j_bad();
}
static int kd_begin(const uint8_t *key,kd_buf *args,kd_buf *out){
    if(kd_j_fd<0){free(args->p);return 0;}
    pthread_mutex_lock(&kd_j_lock);
    kd_count *c=kd_counts;
    while(c&&memcmp(c->key,key,16))c=c->next;
    if(!c){c=calloc(1,sizeof(*c));if(!c)kd_j_bad();memcpy(c->key,key,16);c->next=kd_counts;kd_counts=c;}
    memcpy(args->key,key,16);args->occurrence=++c->n;
    if(kd_j_replay){
        kd_event **slot=kd_lookup(key,c->n),*ev=*slot;
        if(!ev||!ev->result.p||ev->intent.n!=args->n||memcmp(ev->intent.p,args->p,args->n))kd_j_bad();
        *slot=ev->next;*out=ev->result;free(ev->intent.p);free(ev);
    }else{
        kd_record(kd_j_node_started,args);
        memcpy(out->key,key,16);out->occurrence=c->n;
    }
    pthread_mutex_unlock(&kd_j_lock);
    free(args->p);return kd_j_replay;
}
static void kd_finish(kd_buf *out){
    if(kd_j_fd>=0&&!kd_j_replay){
        pthread_mutex_lock(&kd_j_lock);
        kd_record(kd_j_effect_result,out);
        pthread_mutex_unlock(&kd_j_lock);
    }else if(out->pos!=out->n)kd_j_bad();
    free(out->p);
}
static void kd_j_done(void){
    if(kd_j_replay){
        for(unsigned i=0;i<1024;i++)if(kd_pending[i])kd_j_bad();
    }else kd_record(kd_j_run_completed,&(kd_buf){0});
    while(kd_counts){kd_count *next=kd_counts->next;free(kd_counts);kd_counts=next;}
    close(kd_j_fd);
}
static void kd_j_init(void){
    const char *path=getenv("KUDA_DURABLE_JOURNAL"),*id=getenv("KUDA_DURABLE_RUN_ID");
    int inspect=getenv("KUDA_DURABLE_INSPECT")!=NULL;
    if(!path||!*path){if(inspect)kd_j_bad();return;}
    if(id){
        size_t n=strlen(id);
        if(n==32&&strspn(id,"0123456789abcdefABCDEF")==32){
            for(int i=0;i<16;i++){char pair[3]={id[2*i],id[2*i+1],0};kd_j_run[i]=strtoul(pair,NULL,16);}
        }else if(n<=16)memcpy(kd_j_run,id,n);
        else kd_j_bad();
    }
    struct stat st;
    char *file=NULL;
    if(!stat(path,&st)&&S_ISDIR(st.st_mode)){
        if(!id||strlen(id)!=32)kd_j_bad();
        size_t len=strlen(path)+40;
        file=malloc(len);
        if(!file)kd_j_bad();
        snprintf(file,len,"%s/%s.kdj1",path,id);
        path=file;
    }
    kd_j_fd=open(path,inspect?O_RDONLY:O_RDWR|O_CREAT,0600);
    free(file);
    if(kd_j_fd<0||flock(kd_j_fd,LOCK_EX|LOCK_NB)||fstat(kd_j_fd,&st))kd_j_bad();
    kd_j_replay=st.st_size!=0;
    if(inspect){
        if(!id&&st.st_size&&pread(kd_j_fd,kd_j_run,16,16)!=16)kd_j_bad();
        while(lseek(kd_j_fd,0,SEEK_CUR)<st.st_size){kd_buf b=kd_read_record();free(b.p);}
        printf("{\"records\":%llu,\"bytes\":%llu}\n",(unsigned long long)kd_j_seq,(unsigned long long)st.st_size);
        exit(0);
    }
    if(kd_j_replay)kd_index_journal(st.st_size);
    if(atexit(kd_j_done))kd_j_bad();
}
`

// Evaluate arguments once, before taking the journal lock. Persist slice
// contents and scalar result fields, never C addresses or struct padding.
func (e *emitter) emitDurableCall(x *ir.Call, args []string) (string, error) {
	name := strings.ReplaceAll(x.FuncName, ".", "::")
	step := e.curFunc.Name
	if e.curFunc.StepKey != "" {
		step = e.curFunc.StepKey
	}
	key := sha256.Sum256([]byte(step))
	var b, save, load strings.Builder
	b.WriteString("({ kd_buf _ja={0}, _jo={0};")
	fmt.Fprintf(&b, "kd_add(&_ja,%q,%d);", name, len(name))
	output := func(ptr, n string) {
		fmt.Fprintf(&save, "kd_add(&_jo,%s,%s);", ptr, n)
		fmt.Fprintf(&load, "kd_take(&_jo,(void *)(uintptr_t)(%s),%s);", ptr, n)
	}
	scalar := func(v string) { output("&"+v, "sizeof("+v+")") }
	for i, a := range args {
		ty := x.Args[i].Type()
		if ty.Kind == ir.TypeArena || name == "fs::read_file" && i == 0 {
			continue
		}
		v := fmt.Sprintf("_jarg%d", i)
		if ty.Kind == ir.TypeArray {
			fmt.Fprintf(&b, "typeof(&(%s)) %s_ptr=&(%s);", a, v, a)
			v = "(*" + v + "_ptr)"
		} else {
			fmt.Fprintf(&b, "%s %s=(%s);", e.cType(ty), v, a)
		}
		args[i] = v
	}
	var readPtr string
	for i, v := range args {
		ty := x.Args[i].Type()
		if ty.Kind == ir.TypeArena || name == "fs::read_file" && i == 0 {
			continue
		}
		ptr, n := "&"+v, "sizeof("+v+")"
		switch ty.Kind {
		case ir.TypeStr, ir.TypeSlice:
			ptr, n = v+".ptr", v+".len"
		case ir.TypePtr, ir.TypeRef:
			if len(args) != 3 || i != 1 {
				return "", fmt.Errorf("unsupported durable pointer in %s", name)
			}
			ptr, n = v, args[2]
		}
		if (name == "fs::pread" && i == 2) || (i == 1 && (name == "net::read" || name == "net::read_timeout" || name == "p9::read" || name == "plan9::read")) {
			fmt.Fprintf(&b, "size_t _jcap=%s;kd_add(&_ja,&_jcap,sizeof(_jcap));", n)
			readPtr = ptr
		} else {
			fmt.Fprintf(&b, "kd_add(&_ja,%s,%s);", ptr, n)
		}
	}
	var call string
	var err error
	if name == "plan9::mount" || name == "plan9::bind" {
		call = "kd_plan9_" + strings.TrimPrefix(name, "plan9::") + "(" + strings.Join(args, ",") + ")"
	} else {
		call, err = e.emitCallArgs(x, args)
	}
	if err != nil {
		return "", err
	}
	result := "(void)0"
	if x.Ty.Kind != ir.TypeVoid {
		result = "_jr"
		fmt.Fprintf(&b, "%s _jr={0};", e.cType(x.Ty))
		call = "_jr=(" + call + ")"
		if x.Ty.Kind == ir.TypeResult {
			scalar("_jr.err")
			if x.Ty.Elem != nil && x.Ty.Elem.Kind != ir.TypeVoid {
				if x.Ty.Elem.Kind == ir.TypeSlice {
					scalar("_jr.val.len")
					if name == "fs::read_file" {
						arena := args[0]
						if x.Args[0].Type().Kind == ir.TypeArena {
							arena = "&(" + arena + ")"
						}
						fmt.Fprintf(&load, "if(_jr.val.len>_jo.n)kd_j_bad();if(_jr.val.len)_jr.val.ptr=kd_arena_alloc(%s,_jr.val.len,16);", arena)
					} else {
						load.WriteString("if(_jr.val.len>_jo.n)kd_j_bad();_jr.val.ptr=malloc(_jr.val.len);")
					}
					load.WriteString("if(_jr.val.len&&!_jr.val.ptr)kd_j_bad();")
					output("_jr.val.ptr", "_jr.val.len")
				} else {
					scalar("_jr.val")
				}
			}
		} else {
			scalar("_jr")
		}
	}
	if readPtr != "" {
		n := "(_jr>0?(size_t)_jr:0)"
		if x.Ty.Kind == ir.TypeResult {
			n = "(_jr.err?0:(size_t)_jr.val)"
		}
		for _, dst := range []*strings.Builder{&save, &load} {
			fmt.Fprintf(dst, "if(%s>_jcap)kd_j_bad();", n)
		}
		output(readPtr, n)
	}
	if name == "fs::munmap" {
		fmt.Fprintf(&load, "free((void *)(uintptr_t)%s.ptr);", args[0])
	}
	fmt.Fprintf(&b, "if(kd_begin((const uint8_t[]){%s},&_ja,&_jo)){%s}else{%s;%s}kd_finish(&_jo);%s;})", cBytes(key[:16]), load.String(), call, save.String(), result)
	return b.String(), nil
}

func (e *emitter) emitDurableNamespace(b *strings.Builder, ind, op, src, dst, flags string) error {
	x := &ir.Call{FuncName: "plan9::" + op, Args: []ir.Expr{&ir.ConstStr{}, &ir.ConstStr{}, &ir.ConstInt{Ty: ir.TyU64}}, Ty: ir.TyI32}
	call, err := e.emitDurableCall(x, []string{src, dst, flags})
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "%s(void)%s;\n", ind, call)
	return nil
}
