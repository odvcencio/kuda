// Package k8s derives deterministic, least-privilege Kubernetes and CellPool
// manifests directly from a compiled Kuda module, its `.kdreceipt.json`, and
// its `kuda.lock` supply-chain envelope. Pure in-memory; zero external deps.
package k8s

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

// Options configures compiler-derived Kubernetes manifest emission.
type Options struct {
	Name         string
	Namespace    string
	Image        string
	RuntimeClass string
	Replicas     int
	EmitCellPool bool
	ExposePort   int
	AllowUnsafe  bool
}

// PolicySummary summarizes the security and resource policy derived from
// `uses` capabilities, `@budget(...)` limits, and `kuda.lock` provenance.
type PolicySummary struct {
	ReadOnlyRootFS    bool     `json:"read_only_root_fs"`
	DenyAllNet        bool     `json:"deny_all_net"`
	AllowedNetCaps    []string `json:"allowed_net_caps,omitempty"`
	MemoryLimitMiB    int64    `json:"memory_limit_mib"`
	CPUThreads        int      `json:"cpu_threads"`
	DiskWriteLimitMiB int64    `json:"disk_write_limit_mib"`
	UnsafeRows        []string `json:"unsafe_rows,omitempty"`
	LockDigest        string   `json:"lock_digest,omitempty"`
	ReceiptDigest     string   `json:"receipt_digest,omitempty"`
	AutomountSAToken  bool     `json:"automount_sa_token"`
}

// ManifestBundle holds the deterministic multi-document YAML manifest output,
// its SHA-256 digest, the emitted Kubernetes resource kinds, and policy summary.
type ManifestBundle struct {
	YAML          []byte        `json:"-"`
	SHA256        string        `json:"sha256"`
	Resources     []string      `json:"resources"`
	PolicySummary PolicySummary `json:"policy_summary"`
}

const (
	defaultMemMiB  int64 = 32
	defaultDiskMiB int64 = 16
	defaultCPUReq        = "100m"
	mibBytes       int64 = 1024 * 1024
)

// EmitFromModule derives deterministic, least-privilege Kubernetes YAML manifests
// (ServiceAccount, Deployment or CellPool CRD, NetworkPolicy, and optional Service)
// directly from mod, rec, and lock. Fails closed with KD4306 if `/unsafe/*`
// capabilities are present unless opts.AllowUnsafe is true.
func EmitFromModule(mod *ir.Module, rec *ir.Receipt, lock *pkg.Lockfile, opts Options) (*ManifestBundle, error) {
	if mod == nil && rec == nil {
		return nil, fmt.Errorf("k8s: either mod or rec must be non-nil")
	}

	rawName := strings.TrimSpace(opts.Name)
	if rawName == "" && mod != nil {
		rawName = mod.Package
	}
	if rawName == "" && rec != nil {
		rawName = rec.Module
	}
	name := sanitizeK8sName(rawName)

	ns := sanitizeK8sName(opts.Namespace)
	if strings.TrimSpace(opts.Namespace) == "" {
		ns = "default"
	}
	replicas := opts.Replicas
	if replicas < 0 {
		return nil, fmt.Errorf("k8s: invalid replicas %d (must be >= 0)", opts.Replicas)
	}
	if replicas == 0 {
		replicas = 1
	}
	if opts.ExposePort < 0 || opts.ExposePort > 65535 {
		return nil, fmt.Errorf("k8s: invalid expose port %d (must be in 0..65535)", opts.ExposePort)
	}
	image := strings.TrimSpace(opts.Image)
	if image == "" {
		image = fmt.Sprintf("ghcr.io/odvcencio/%s:latest", name)
	}
	for _, r := range opts.Image {
		if r < 0x20 || r == 0x7f {
			return nil, fmt.Errorf("k8s: invalid image %q (must not contain ASCII control characters)", opts.Image)
		}
	}
	runtimeClass := opts.RuntimeClass
	if runtimeClass != "" && !isValidRFC1123Subdomain(runtimeClass) {
		return nil, fmt.Errorf("k8s: invalid runtimeClassName %q (must be a valid RFC 1123 DNS subdomain)", runtimeClass)
	}

	// 1. Collect deduplicated sorted `uses` capability rows.
	usesSet := make(map[string]bool)
	unsafeSet := make(map[string]bool)
	addUse := func(raw string) {
		row := normalizeUseRow(raw)
		if row == "" {
			return
		}
		usesSet[row] = true
		p, _ := splitUseRow(row)
		if isUnsafeCapPath(p) {
			unsafeSet[row] = true
		}
	}
	if mod != nil {
		for _, fn := range mod.Funcs {
			for _, u := range fn.Uses {
				addUse(u.String())
			}
		}
		for _, ex := range mod.Externs {
			for _, u := range ex.Uses {
				addUse(u.String())
			}
		}
	}
	if rec != nil {
		for _, u := range rec.Capabilities {
			addUse(u)
		}
		for _, fr := range rec.Functions {
			for _, u := range fr.Uses {
				addUse(u)
			}
		}
	}
	if lock != nil {
		for _, lp := range lock.Packages {
			for _, u := range lp.Uses {
				addUse(u)
			}
			for _, u := range lp.UnsafeRows {
				row := normalizeUseRow(u)
				if row != "" {
					usesSet[row] = true
					unsafeSet[row] = true
				}
			}
		}
	}

	allUses := sortedSetKeys(usesSet)
	unsafeRows := sortedSetKeys(unsafeSet)
	if len(unsafeRows) > 0 && !opts.AllowUnsafe {
		return nil, fmt.Errorf("KD4306: refusing to emit Kubernetes manifest with unapproved /unsafe capability row(s) %v (set AllowUnsafe=true to override)", unsafeRows)
	}

	// 2. Derive security policy directly from capability lattice.
	readOnlyRootFS := true
	automountSAToken := false
	var allowedNet []string
	for _, row := range allUses {
		p, mode := splitUseRow(row)
		if p == "/k8s" || strings.HasPrefix(p, "/k8s/") {
			automountSAToken = true
		}
		if (p == "/fs" || strings.HasPrefix(p, "/fs/")) && (mode == "wo" || mode == "rw" || mode == "ctl") {
			readOnlyRootFS = false
		}
		if p == "/net" || strings.HasPrefix(p, "/net/") {
			allowedNet = append(allowedNet, row)
		}
	}
	denyAllNet := len(allowedNet) == 0

	// 3. Derive resource requests/limits directly from @budget(...) and kuda.lock.
	var maxArena, maxStack, maxDisk int64
	var maxThreads int
	var hasDiskBudget bool

	applyBudget := func(arena, threads, disk, stack int64, sawDisk bool) {
		if arena > maxArena {
			maxArena = arena
		}
		if stack > maxStack {
			maxStack = stack
		}
		if int(threads) > maxThreads {
			maxThreads = int(threads)
		}
		if sawDisk {
			hasDiskBudget = true
			if disk > maxDisk {
				maxDisk = disk
			}
		}
	}
	if mod != nil {
		for _, fn := range mod.Funcs {
			for _, attr := range fn.Attrs {
				if arena, threads, disk, stack, sawDisk, ok := parseBudgetAttr(attr); ok {
					applyBudget(arena, threads, disk, stack, sawDisk)
				}
			}
		}
	}
	if lock != nil {
		for _, lp := range lock.Packages {
			applyBudget(lp.MaxArenaBytes, int64(lp.MaxThreads), lp.MaxDiskWrite, lp.MaxStackBytes, lp.MaxDiskWrite > 0)
		}
	}

	memBytes := maxArena + maxStack
	memMiB := ceilMiB(memBytes)
	if memMiB <= 0 {
		memMiB = defaultMemMiB
	}
	diskMiBSummary := int64(0)
	diskMiBYAML := defaultDiskMiB
	if hasDiskBudget {
		diskMiBSummary = ceilMiB(maxDisk)
		if diskMiBSummary > 0 {
			diskMiBYAML = diskMiBSummary
		}
	}
	cpuYAML := defaultCPUReq
	if maxThreads > 0 {
		cpuYAML = strconv.Itoa(maxThreads)
	}

	// 4. Compute deterministic provenance digests.
	lockDigest := ""
	if lock != nil {
		s := sha256.Sum256(lock.Format())
		lockDigest = hex.EncodeToString(s[:])
	}
	receiptDigest := ""
	if rec != nil {
		if rb, err := json.Marshal(rec); err == nil {
			s := sha256.Sum256(rb)
			receiptDigest = hex.EncodeToString(s[:])
		}
	}

	summary := PolicySummary{
		ReadOnlyRootFS:    readOnlyRootFS,
		DenyAllNet:        denyAllNet,
		AllowedNetCaps:    allowedNet,
		MemoryLimitMiB:    memMiB,
		CPUThreads:        maxThreads,
		DiskWriteLimitMiB: diskMiBSummary,
		UnsafeRows:        unsafeRows,
		LockDigest:        lockDigest,
		ReceiptDigest:     receiptDigest,
		AutomountSAToken:  automountSAToken,
	}

	// 5. Render deterministic multi-document YAML.
	var b strings.Builder
	var resources []string
	usesAnnotation := strings.Join(allUses, ",")

	// Document 1: ServiceAccount
	resources = append(resources, "ServiceAccount")
	fmt.Fprintf(&b, "apiVersion: v1\n")
	fmt.Fprintf(&b, "kind: ServiceAccount\n")
	fmt.Fprintf(&b, "metadata:\n")
	fmt.Fprintf(&b, "  name: %s\n", name)
	fmt.Fprintf(&b, "  namespace: %s\n", ns)
	fmt.Fprintf(&b, "  labels:\n")
	fmt.Fprintf(&b, "    app.kubernetes.io/name: %s\n", name)
	fmt.Fprintf(&b, "    app.kubernetes.io/managed-by: kuda\n")
	fmt.Fprintf(&b, "automountServiceAccountToken: %t\n", automountSAToken)

	// Document 2: CellPool CRD or Deployment
	b.WriteString("---\n")
	if opts.EmitCellPool {
		resources = append(resources, "CellPool")
		fmt.Fprintf(&b, "apiVersion: cells.m31labs.dev/v1alpha1\n")
		fmt.Fprintf(&b, "kind: CellPool\n")
	} else {
		resources = append(resources, "Deployment")
		fmt.Fprintf(&b, "apiVersion: apps/v1\n")
		fmt.Fprintf(&b, "kind: Deployment\n")
	}
	fmt.Fprintf(&b, "metadata:\n")
	fmt.Fprintf(&b, "  name: %s\n", name)
	fmt.Fprintf(&b, "  namespace: %s\n", ns)
	fmt.Fprintf(&b, "  labels:\n")
	fmt.Fprintf(&b, "    app.kubernetes.io/name: %s\n", name)
	fmt.Fprintf(&b, "    app.kubernetes.io/managed-by: kuda\n")
	writeAnnotations(&b, 2, receiptDigest, lockDigest, usesAnnotation, len(unsafeRows))
	fmt.Fprintf(&b, "spec:\n")
	fmt.Fprintf(&b, "  replicas: %d\n", replicas)
	if !opts.EmitCellPool {
		fmt.Fprintf(&b, "  selector:\n")
		fmt.Fprintf(&b, "    matchLabels:\n")
		fmt.Fprintf(&b, "      app.kubernetes.io/name: %s\n", name)
	}
	fmt.Fprintf(&b, "  template:\n")
	fmt.Fprintf(&b, "    metadata:\n")
	fmt.Fprintf(&b, "      labels:\n")
	fmt.Fprintf(&b, "        app.kubernetes.io/name: %s\n", name)
	writeAnnotations(&b, 6, receiptDigest, lockDigest, usesAnnotation, len(unsafeRows))
	fmt.Fprintf(&b, "    spec:\n")
	fmt.Fprintf(&b, "      serviceAccountName: %s\n", name)
	fmt.Fprintf(&b, "      automountServiceAccountToken: %t\n", automountSAToken)
	if runtimeClass != "" {
		fmt.Fprintf(&b, "      runtimeClassName: %s\n", runtimeClass)
	}
	fmt.Fprintf(&b, "      securityContext:\n")
	fmt.Fprintf(&b, "        runAsNonRoot: true\n")
	fmt.Fprintf(&b, "        seccompProfile:\n")
	fmt.Fprintf(&b, "          type: RuntimeDefault\n")
	fmt.Fprintf(&b, "      containers:\n")
	fmt.Fprintf(&b, "        - name: %s\n", name)
	fmt.Fprintf(&b, "          image: %s\n", strconv.Quote(image))
	if opts.ExposePort > 0 {
		fmt.Fprintf(&b, "          ports:\n")
		fmt.Fprintf(&b, "            - name: app\n")
		fmt.Fprintf(&b, "              containerPort: %d\n", opts.ExposePort)
	}
	fmt.Fprintf(&b, "          securityContext:\n")
	fmt.Fprintf(&b, "            runAsNonRoot: true\n")
	fmt.Fprintf(&b, "            allowPrivilegeEscalation: false\n")
	fmt.Fprintf(&b, "            readOnlyRootFilesystem: %t\n", readOnlyRootFS)
	fmt.Fprintf(&b, "            capabilities:\n")
	fmt.Fprintf(&b, "              drop:\n")
	fmt.Fprintf(&b, "                - \"ALL\"\n")
	fmt.Fprintf(&b, "            seccompProfile:\n")
	fmt.Fprintf(&b, "              type: RuntimeDefault\n")
	fmt.Fprintf(&b, "          resources:\n")
	fmt.Fprintf(&b, "            requests:\n")
	fmt.Fprintf(&b, "              memory: \"%dMi\"\n", memMiB)
	fmt.Fprintf(&b, "              cpu: %s\n", strconv.Quote(cpuYAML))
	fmt.Fprintf(&b, "              ephemeral-storage: \"%dMi\"\n", diskMiBYAML)
	fmt.Fprintf(&b, "            limits:\n")
	fmt.Fprintf(&b, "              memory: \"%dMi\"\n", memMiB)
	fmt.Fprintf(&b, "              cpu: %s\n", strconv.Quote(cpuYAML))
	fmt.Fprintf(&b, "              ephemeral-storage: \"%dMi\"\n", diskMiBYAML)

	// Document 3: NetworkPolicy (default-deny unless /net* capability declared)
	b.WriteString("---\n")
	resources = append(resources, "NetworkPolicy")
	fmt.Fprintf(&b, "apiVersion: networking.k8s.io/v1\n")
	fmt.Fprintf(&b, "kind: NetworkPolicy\n")
	fmt.Fprintf(&b, "metadata:\n")
	fmt.Fprintf(&b, "  name: %s\n", name)
	fmt.Fprintf(&b, "  namespace: %s\n", ns)
	fmt.Fprintf(&b, "  labels:\n")
	fmt.Fprintf(&b, "    app.kubernetes.io/name: %s\n", name)
	fmt.Fprintf(&b, "    app.kubernetes.io/managed-by: kuda\n")
	if !denyAllNet {
		fmt.Fprintf(&b, "  annotations:\n")
		fmt.Fprintf(&b, "    kuda.m31labs.dev/allowed-net-caps: %s\n", strconv.Quote(strings.Join(allowedNet, ",")))
	}
	fmt.Fprintf(&b, "spec:\n")
	fmt.Fprintf(&b, "  podSelector:\n")
	fmt.Fprintf(&b, "    matchLabels:\n")
	fmt.Fprintf(&b, "      app.kubernetes.io/name: %s\n", name)
	fmt.Fprintf(&b, "  policyTypes:\n")
	fmt.Fprintf(&b, "    - Ingress\n")
	fmt.Fprintf(&b, "    - Egress\n")
	if denyAllNet {
		fmt.Fprintf(&b, "  ingress: []\n")
		fmt.Fprintf(&b, "  egress: []\n")
	} else {
		if opts.ExposePort > 0 {
			fmt.Fprintf(&b, "  ingress:\n")
			fmt.Fprintf(&b, "    - ports:\n")
			fmt.Fprintf(&b, "        - protocol: TCP\n")
			fmt.Fprintf(&b, "          port: %d\n", opts.ExposePort)
		} else {
			fmt.Fprintf(&b, "  ingress: []\n")
		}
		fmt.Fprintf(&b, "  egress:\n")
		fmt.Fprintf(&b, "    - ports:\n")
		fmt.Fprintf(&b, "        - protocol: UDP\n")
		fmt.Fprintf(&b, "          port: 53\n")
		fmt.Fprintf(&b, "        - protocol: TCP\n")
		fmt.Fprintf(&b, "          port: 53\n")
		fmt.Fprintf(&b, "    - ports:\n")
		fmt.Fprintf(&b, "        - protocol: TCP\n")
		fmt.Fprintf(&b, "          port: 443\n")
		if opts.ExposePort > 0 {
			fmt.Fprintf(&b, "        - protocol: TCP\n")
			fmt.Fprintf(&b, "          port: %d\n", opts.ExposePort)
		}
	}

	// Document 4: optional Service
	if opts.ExposePort > 0 {
		b.WriteString("---\n")
		resources = append(resources, "Service")
		fmt.Fprintf(&b, "apiVersion: v1\n")
		fmt.Fprintf(&b, "kind: Service\n")
		fmt.Fprintf(&b, "metadata:\n")
		fmt.Fprintf(&b, "  name: %s\n", name)
		fmt.Fprintf(&b, "  namespace: %s\n", ns)
		fmt.Fprintf(&b, "  labels:\n")
		fmt.Fprintf(&b, "    app.kubernetes.io/name: %s\n", name)
		fmt.Fprintf(&b, "    app.kubernetes.io/managed-by: kuda\n")
		fmt.Fprintf(&b, "spec:\n")
		fmt.Fprintf(&b, "  selector:\n")
		fmt.Fprintf(&b, "    app.kubernetes.io/name: %s\n", name)
		fmt.Fprintf(&b, "  ports:\n")
		fmt.Fprintf(&b, "    - name: app\n")
		fmt.Fprintf(&b, "      port: %d\n", opts.ExposePort)
		fmt.Fprintf(&b, "      targetPort: %d\n", opts.ExposePort)
	}

	yamlBytes := []byte(b.String())
	sum := sha256.Sum256(yamlBytes)
	return &ManifestBundle{
		YAML:          yamlBytes,
		SHA256:        hex.EncodeToString(sum[:]),
		Resources:     resources,
		PolicySummary: summary,
	}, nil
}

func writeAnnotations(b *strings.Builder, indent int, receiptDigest, lockDigest, usesAnnotation string, unsafeCount int) {
	pad := strings.Repeat(" ", indent)
	fmt.Fprintf(b, "%sannotations:\n", pad)
	fmt.Fprintf(b, "%s  kuda.m31labs.dev/receipt-sha256: %s\n", pad, strconv.Quote(receiptDigest))
	fmt.Fprintf(b, "%s  kuda.m31labs.dev/lock-sha256: %s\n", pad, strconv.Quote(lockDigest))
	fmt.Fprintf(b, "%s  kuda.m31labs.dev/uses: %s\n", pad, strconv.Quote(usesAnnotation))
	fmt.Fprintf(b, "%s  kuda.m31labs.dev/unsafe-count: %s\n", pad, strconv.Quote(strconv.Itoa(unsafeCount)))
}

func isValidRFC1123Subdomain(s string) bool {
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	labels := strings.Split(s, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			isAlnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
			if i == 0 || i == len(label)-1 {
				if !isAlnum {
					return false
				}
			} else if !isAlnum && c != '-' {
				return false
			}
		}
	}
	return true
}

func sanitizeK8sName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "::", "-")
	s = strings.ReplaceAll(s, ".", "-")
	s = strings.ReplaceAll(s, "_", "-")
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 63 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "kuda-app"
	}
	return out
}

func normalizeUseRow(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	p, m := splitUseRow(s)
	if p == "" {
		return ""
	}
	return p + ":" + m
}

func splitUseRow(row string) (path, mode string) {
	idx := strings.LastIndexByte(row, ':')
	if idx < 0 {
		return strings.TrimSpace(row), "ro"
	}
	return strings.TrimSpace(row[:idx]), strings.ToLower(strings.TrimSpace(row[idx+1:]))
}

func isUnsafeCapPath(path string) bool {
	return path == "/unsafe" || strings.HasPrefix(path, "/unsafe/")
}

func parseBudgetAttr(attr string) (arena, threads, disk, stack int64, sawDisk, ok bool) {
	s := strings.TrimSpace(attr)
	if !strings.HasPrefix(s, "budget(") || !strings.HasSuffix(s, ")") {
		return 0, 0, 0, 0, false, false
	}
	inner := s[len("budget(") : len(s)-1]
	for _, part := range strings.Split(inner, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.TrimSpace(kv[0])
		v, err := strconv.ParseInt(strings.TrimSpace(kv[1]), 10, 64)
		if err != nil || v < 0 {
			continue
		}
		ok = true
		switch k {
		case "arena":
			arena = v
		case "threads":
			threads = v
		case "disk_write":
			disk = v
			sawDisk = true
		case "stack":
			stack = v
		}
	}
	return arena, threads, disk, stack, sawDisk, ok
}

func ceilMiB(bytes int64) int64 {
	if bytes <= 0 {
		return 0
	}
	return (bytes + mibBytes - 1) / mibBytes
}

func sortedSetKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
