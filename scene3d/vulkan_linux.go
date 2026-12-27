//go:build linux && amd64 && !kuda_static

package scene3d

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// VulkanDeviceInfo describes a physical Vulkan device discovered via libvulkan.so.1.
type VulkanDeviceInfo struct {
	Name       string
	DriverName string
	DriverInfo string
	VendorID   uint32
	DeviceID   uint32
	DeviceType uint32
	APIVersion uint32
	Index      int
}

type vkCompiledShaders struct {
	vertHash string
	fragHash string
	vertSPV  []uint32
	fragSPV  []uint32
}

var (
	vkMu          sync.Mutex
	vkShaderCache = make(map[string]*vkCompiledShaders)
	vkLibHandle   uintptr
	vkLibChecked  bool
)

func loadVulkanLib() (uintptr, uintptr, error) {
	vkMu.Lock()
	defer vkMu.Unlock()
	if !vkLibChecked {
		vkLibChecked = true
		vkLibHandle = vkDlopen("libvulkan.so.1")
		if vkLibHandle == 0 {
			vkLibHandle = vkDlopen("libvulkan.so")
		}
	}
	if vkLibHandle == 0 {
		return 0, 0, fmt.Errorf("%w: could not dlopen libvulkan.so.1", ErrVulkanUnavailable)
	}
	getInstProc := vkDlsym(vkLibHandle, "vkGetInstanceProcAddr")
	if getInstProc == 0 {
		return 0, 0, fmt.Errorf("%w: missing vkGetInstanceProcAddr", ErrVulkanUnavailable)
	}
	return vkLibHandle, getInstProc, nil
}

// VulkanAvailable reports whether libvulkan.so.1 and glslangValidator are available.
func VulkanAvailable() bool {
	if _, _, err := loadVulkanLib(); err != nil {
		return false
	}
	_, err := exec.LookPath("glslangValidator")
	return err == nil
}

func cstr(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}

func cBytes(s string) []byte {
	return append([]byte(s), 0)
}

func vkInstProc(getInstProc, inst uintptr, name string) uintptr {
	b := cBytes(name)
	p := vkCall(getInstProc, inst, uintptr(unsafe.Pointer(&b[0])))
	runtime.KeepAlive(b)
	return p
}

func vkDevProc(getDevProc, dev uintptr, name string) uintptr {
	b := cBytes(name)
	p := vkCall(getDevProc, dev, uintptr(unsafe.Pointer(&b[0])))
	runtime.KeepAlive(b)
	return p
}

func compileGLSL450ToSPV(prog gfx3d.ShaderProgram) (*vkCompiledShaders, error) {
	bundle, err := gfx3d.CompileShader(prog, gfx3d.TargetGLSL450)
	if err != nil {
		return nil, err
	}
	art := bundle.Artifacts[gfx3d.TargetGLSL450]

	vkMu.Lock()
	if cached, ok := vkShaderCache[art.SHA256]; ok {
		vkMu.Unlock()
		return cached, nil
	}
	vkMu.Unlock()

	glslang, err := exec.LookPath("glslangValidator")
	if err != nil {
		return nil, fmt.Errorf("%w: glslangValidator not found: %v", ErrVulkanUnavailable, err)
	}
	spirvVal, _ := exec.LookPath("spirv-val")

	tmp, err := os.MkdirTemp("", "kuda-vk-spv-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)

	compileStage := func(stage, src string) ([]uint32, error) {
		inPath := filepath.Join(tmp, "shader."+stage)
		outPath := filepath.Join(tmp, "shader."+stage+".spv")
		if err := os.WriteFile(inPath, []byte(src), 0o600); err != nil {
			return nil, err
		}
		out, err := exec.Command(glslang, "-V", "--target-env", "vulkan1.2", "-S", stage, "-o", outPath, inPath).CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("glslangValidator (%s): %v\n%s\n%s", stage, err, string(out), src)
		}
		if spirvVal != "" {
			if vout, err := exec.Command(spirvVal, outPath).CombinedOutput(); err != nil {
				return nil, fmt.Errorf("spirv-val (%s): %v\n%s", stage, err, string(vout))
			}
		}
		raw, err := os.ReadFile(outPath)
		if err != nil {
			return nil, err
		}
		if len(raw)%4 != 0 || len(raw) == 0 {
			return nil, fmt.Errorf("invalid SPIR-V length %d", len(raw))
		}
		words := make([]uint32, len(raw)/4)
		for i := range words {
			words[i] = binary.LittleEndian.Uint32(raw[i*4:])
		}
		return words, nil
	}

	vs, err := compileStage("vert", art.Vertex)
	if err != nil {
		return nil, err
	}
	fs, err := compileStage("frag", art.Fragment)
	if err != nil {
		return nil, err
	}
	cs := &vkCompiledShaders{
		vertHash: art.SHA256,
		fragHash: art.SHA256,
		vertSPV:  vs,
		fragSPV:  fs,
	}
	vkMu.Lock()
	vkShaderCache[art.SHA256] = cs
	vkMu.Unlock()
	return cs, nil
}

func createVKInstance(getInstProc uintptr) (uintptr, error) {
	pCreateInst := vkInstProc(getInstProc, 0, "vkCreateInstance")
	if pCreateInst == 0 {
		return 0, fmt.Errorf("%w: missing vkCreateInstance", ErrVulkanUnavailable)
	}
	appName := cBytes("kuda-scene3d")
	engName := cBytes("kuda")
	appInfo := vkApplicationInfo{
		SType:              vkSTypeApplicationInfo,
		PApplicationName:   uintptr(unsafe.Pointer(&appName[0])),
		ApplicationVersion: 1,
		PEngineName:        uintptr(unsafe.Pointer(&engName[0])),
		EngineVersion:      1,
		APIVersion:         vkAPIVersion1_2,
	}
	ci := vkInstanceCreateInfo{
		SType:            vkSTypeInstanceCreateInfo,
		PApplicationInfo: uintptr(unsafe.Pointer(&appInfo)),
	}
	var inst uintptr
	res := int32(vkCall(pCreateInst, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&inst))))
	runtime.KeepAlive(appName)
	runtime.KeepAlive(engName)
	runtime.KeepAlive(&appInfo)
	runtime.KeepAlive(&ci)
	if res != vkSuccess || inst == 0 {
		return 0, fmt.Errorf("vkCreateInstance failed: VkResult=%d", res)
	}
	return inst, nil
}

func enumerateVKDevices(getInstProc, inst uintptr) ([]uintptr, []VulkanDeviceInfo, []uint64, error) {
	pEnum := vkInstProc(getInstProc, inst, "vkEnumeratePhysicalDevices")
	pProps := vkInstProc(getInstProc, inst, "vkGetPhysicalDeviceProperties")
	var count uint32
	if res := int32(vkCall(pEnum, inst, uintptr(unsafe.Pointer(&count)), 0)); res != vkSuccess || count == 0 {
		return nil, nil, nil, fmt.Errorf("%w: vkEnumeratePhysicalDevices count=%d res=%d", ErrVulkanUnavailable, count, res)
	}
	phys := make([]uintptr, count)
	if res := int32(vkCall(pEnum, inst, uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&phys[0])))); res != vkSuccess {
		return nil, nil, nil, fmt.Errorf("vkEnumeratePhysicalDevices failed: %d", res)
	}
	infos := make([]VulkanDeviceInfo, count)
	minUBOs := make([]uint64, count)
	var propsBuf [824]byte
	for i, pd := range phys {
		propsBuf = [824]byte{}
		vkCall(pProps, pd, uintptr(unsafe.Pointer(&propsBuf[0])))
		apiVer := binary.LittleEndian.Uint32(propsBuf[0:4])
		vendor := binary.LittleEndian.Uint32(propsBuf[8:12])
		devID := binary.LittleEndian.Uint32(propsBuf[12:16])
		devType := binary.LittleEndian.Uint32(propsBuf[16:20])
		name := cstr(propsBuf[20 : 20+256])
		minAlign := binary.LittleEndian.Uint64(propsBuf[616:624])
		if minAlign == 0 {
			minAlign = 256
		}
		infos[i] = VulkanDeviceInfo{
			Index:      i,
			Name:       name,
			VendorID:   vendor,
			DeviceID:   devID,
			DeviceType: devType,
			APIVersion: apiVer,
		}
		minUBOs[i] = minAlign
	}
	runtime.KeepAlive(phys)
	return phys, infos, minUBOs, nil
}

// ListVulkanDevices enumerates all physical Vulkan devices visible on this host.
func ListVulkanDevices() ([]VulkanDeviceInfo, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, getInstProc, err := loadVulkanLib()
	if err != nil {
		return nil, err
	}
	inst, err := createVKInstance(getInstProc)
	if err != nil {
		return nil, err
	}
	pDestroy := vkInstProc(getInstProc, inst, "vkDestroyInstance")
	defer vkCall(pDestroy, inst, 0)

	_, infos, _, err := enumerateVKDevices(getInstProc, inst)
	return infos, err
}

func orderDeviceCandidates(infos []VulkanDeviceInfo) []int {
	pref := strings.ToLower(strings.TrimSpace(os.Getenv("KUDA_VULKAN_DEVICE")))
	order := make([]int, 0, len(infos))
	addIf := func(fn func(VulkanDeviceInfo) bool) {
		for _, info := range infos {
			if fn(info) {
				order = append(order, info.Index)
			}
		}
	}
	switch pref {
	case "llvmpipe", "cpu", "software":
		addIf(func(d VulkanDeviceInfo) bool { return d.DeviceType == vkPhysicalDeviceTypeCPU })
		addIf(func(d VulkanDeviceInfo) bool { return d.DeviceType == vkPhysicalDeviceTypeDiscreteGPU })
		addIf(func(d VulkanDeviceInfo) bool { return d.DeviceType == vkPhysicalDeviceTypeIntegratedGPU })
	default:
		addIf(func(d VulkanDeviceInfo) bool { return d.DeviceType == vkPhysicalDeviceTypeDiscreteGPU })
		addIf(func(d VulkanDeviceInfo) bool { return d.DeviceType == vkPhysicalDeviceTypeIntegratedGPU })
		addIf(func(d VulkanDeviceInfo) bool { return d.DeviceType == vkPhysicalDeviceTypeCPU })
	}
	// Append any remaining device types (e.g. VIRTUAL_GPU).
	seen := make(map[int]bool, len(order))
	for _, idx := range order {
		seen[idx] = true
	}
	for _, info := range infos {
		if !seen[info.Index] {
			order = append(order, info.Index)
		}
	}
	return order
}

func findMemoryType(memProps *vkPhysicalDeviceMemoryProperties, typeBits, required uint32) (uint32, bool) {
	for i := uint32(0); i < memProps.MemoryTypeCount && i < 32; i++ {
		if (typeBits&(1<<i)) != 0 && (memProps.MemoryTypes[i].PropertyFlags&required) == required {
			return i, true
		}
	}
	return 0, false
}

func alignUpU64(v, a uint64) uint64 {
	if a <= 1 {
		return v
	}
	return (v + a - 1) &^ (a - 1)
}

func renderVulkanOffscreen(s *Scene, width, height int) (*RenderFrame, error) {
	t0 := time.Now()
	s.Graph.UpdateWorldMatrices()

	spv, err := compileGLSL450ToSPV(DefaultShaderProgram())
	if err != nil {
		return nil, err
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, getInstProc, err := loadVulkanLib()
	if err != nil {
		return nil, err
	}
	inst, err := createVKInstance(getInstProc)
	if err != nil {
		return nil, err
	}
	pDestroyInst := vkInstProc(getInstProc, inst, "vkDestroyInstance")
	defer vkCall(pDestroyInst, inst, 0)

	phys, infos, minUBOs, err := enumerateVKDevices(getInstProc, inst)
	if err != nil {
		return nil, err
	}
	order := orderDeviceCandidates(infos)
	var errs []string
	for _, idx := range order {
		frame, err := renderOnPhysicalDevice(getInstProc, inst, phys[idx], infos[idx], minUBOs[idx], s, spv, width, height, t0)
		if err == nil {
			return frame, nil
		}
		errs = append(errs, fmt.Sprintf("%s: %v", infos[idx].Name, err))
	}
	return nil, fmt.Errorf("scene3d: all Vulkan devices failed: %s", strings.Join(errs, "; "))
}

func renderOnPhysicalDevice(
	getInstProc, inst, pd uintptr,
	info VulkanDeviceInfo,
	minUBOAlign uint64,
	s *Scene,
	spv *vkCompiledShaders,
	width, height int,
	t0 time.Time,
) (*RenderFrame, error) {
	pGetQF := vkInstProc(getInstProc, inst, "vkGetPhysicalDeviceQueueFamilyProperties")
	pGetMemProps := vkInstProc(getInstProc, inst, "vkGetPhysicalDeviceMemoryProperties")
	pCreateDev := vkInstProc(getInstProc, inst, "vkCreateDevice")
	pGetDevProc := vkInstProc(getInstProc, inst, "vkGetDeviceProcAddr")

	// Find graphics queue family.
	var qfCount uint32
	vkCall(pGetQF, pd, uintptr(unsafe.Pointer(&qfCount)), 0)
	if qfCount == 0 {
		return nil, fmt.Errorf("no queue families")
	}
	qfs := make([]vkQueueFamilyProperties, qfCount)
	vkCall(pGetQF, pd, uintptr(unsafe.Pointer(&qfCount)), uintptr(unsafe.Pointer(&qfs[0])))
	gfxFamily := -1
	for i, qf := range qfs {
		if qf.QueueFlags&vkQueueGraphicsBit != 0 && qf.QueueCount > 0 {
			gfxFamily = i
			break
		}
	}
	if gfxFamily < 0 {
		return nil, fmt.Errorf("no graphics queue family")
	}

	var memProps vkPhysicalDeviceMemoryProperties
	vkCall(pGetMemProps, pd, uintptr(unsafe.Pointer(&memProps)))

	prio := float32(1.0)
	qci := vkDeviceQueueCreateInfo{
		SType:            vkSTypeDeviceQueueCreateInfo,
		QueueFamilyIndex: uint32(gfxFamily),
		QueueCount:       1,
		PQueuePriorities: uintptr(unsafe.Pointer(&prio)),
	}
	dci := vkDeviceCreateInfo{
		SType:                vkSTypeDeviceCreateInfo,
		QueueCreateInfoCount: 1,
		PQueueCreateInfos:    uintptr(unsafe.Pointer(&qci)),
	}
	var dev uintptr
	res := int32(vkCall(pCreateDev, pd, uintptr(unsafe.Pointer(&dci)), 0, uintptr(unsafe.Pointer(&dev))))
	runtime.KeepAlive(&prio)
	runtime.KeepAlive(&qci)
	runtime.KeepAlive(&dci)
	if res != vkSuccess || dev == 0 {
		return nil, fmt.Errorf("vkCreateDevice=%d", res)
	}
	dp := func(name string) uintptr { return vkDevProc(pGetDevProc, dev, name) }

	pDestroyDev := dp("vkDestroyDevice")
	pWaitIdle := dp("vkDeviceWaitIdle")
	defer func() {
		vkCall(pWaitIdle, dev)
		vkCall(pDestroyDev, dev, 0)
	}()

	pGetQueue := dp("vkGetDeviceQueue")
	pCreateBuf := dp("vkCreateBuffer")
	pDestroyBuf := dp("vkDestroyBuffer")
	pGetBufMemReq := dp("vkGetBufferMemoryRequirements")
	pBindBufMem := dp("vkBindBufferMemory")
	pCreateImg := dp("vkCreateImage")
	pDestroyImg := dp("vkDestroyImage")
	pGetImgMemReq := dp("vkGetImageMemoryRequirements")
	pBindImgMem := dp("vkBindImageMemory")
	pCreateView := dp("vkCreateImageView")
	pDestroyView := dp("vkDestroyImageView")
	pAllocMem := dp("vkAllocateMemory")
	pFreeMem := dp("vkFreeMemory")
	pMapMem := dp("vkMapMemory")
	pUnmapMem := dp("vkUnmapMemory")
	pCreateShader := dp("vkCreateShaderModule")
	pDestroyShader := dp("vkDestroyShaderModule")
	pCreateDSL := dp("vkCreateDescriptorSetLayout")
	pDestroyDSL := dp("vkDestroyDescriptorSetLayout")
	pCreateDPool := dp("vkCreateDescriptorPool")
	pDestroyDPool := dp("vkDestroyDescriptorPool")
	pAllocDS := dp("vkAllocateDescriptorSets")
	pUpdateDS := dp("vkUpdateDescriptorSets")
	pCreatePLayout := dp("vkCreatePipelineLayout")
	pDestroyPLayout := dp("vkDestroyPipelineLayout")
	pCreateRP := dp("vkCreateRenderPass")
	pDestroyRP := dp("vkDestroyRenderPass")
	pCreateGPipes := dp("vkCreateGraphicsPipelines")
	pDestroyPipe := dp("vkDestroyPipeline")
	pCreateFB := dp("vkCreateFramebuffer")
	pDestroyFB := dp("vkDestroyFramebuffer")
	pCreateCPool := dp("vkCreateCommandPool")
	pDestroyCPool := dp("vkDestroyCommandPool")
	pAllocCB := dp("vkAllocateCommandBuffers")
	pBeginCB := dp("vkBeginCommandBuffer")
	pEndCB := dp("vkEndCommandBuffer")
	pCmdBeginRP := dp("vkCmdBeginRenderPass")
	pCmdEndRP := dp("vkCmdEndRenderPass")
	pCmdBindPipe := dp("vkCmdBindPipeline")
	pCmdBindVB := dp("vkCmdBindVertexBuffers")
	pCmdBindDS := dp("vkCmdBindDescriptorSets")
	pCmdDraw := dp("vkCmdDraw")
	pCmdBarrier := dp("vkCmdPipelineBarrier")
	pCmdCopyImgBuf := dp("vkCmdCopyImageToBuffer")
	pCreateFence := dp("vkCreateFence")
	pDestroyFence := dp("vkDestroyFence")
	pWaitFences := dp("vkWaitForFences")
	pQueueSubmit := dp("vkQueueSubmit")

	var queue uintptr
	vkCall(pGetQueue, dev, uintptr(gfxFamily), 0, uintptr(unsafe.Pointer(&queue)))
	if queue == 0 {
		return nil, fmt.Errorf("vkGetDeviceQueue returned null queue")
	}

	createBuffer := func(size uint64, usage, memFlags uint32) (uint64, uint64, error) {
		ci := vkBufferCreateInfo{
			SType:       vkSTypeBufferCreateInfo,
			Size:        size,
			Usage:       usage,
			SharingMode: vkSharingModeExclusive,
		}
		var buf uint64
		r := int32(vkCall(pCreateBuf, dev, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&buf))))
		runtime.KeepAlive(&ci)
		if r != vkSuccess || buf == 0 {
			return 0, 0, fmt.Errorf("vkCreateBuffer=%d buf=0x%x", r, buf)
		}
		var req vkMemoryRequirements
		vkCall(pGetBufMemReq, dev, uintptr(buf), uintptr(unsafe.Pointer(&req)))
		mt, ok := findMemoryType(&memProps, req.MemoryTypeBits, memFlags)
		if !ok {
			vkCall(pDestroyBuf, dev, uintptr(buf), 0)
			return 0, 0, fmt.Errorf("no matching buffer memory type")
		}
		mai := vkMemoryAllocateInfo{
			SType:           vkSTypeMemoryAllocateInfo,
			AllocationSize:  req.Size,
			MemoryTypeIndex: mt,
		}
		var mem uint64
		r = int32(vkCall(pAllocMem, dev, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&mem))))
		runtime.KeepAlive(&mai)
		if r != vkSuccess || mem == 0 {
			vkCall(pDestroyBuf, dev, uintptr(buf), 0)
			return 0, 0, fmt.Errorf("vkAllocateMemory(buf)=%d mem=0x%x", r, mem)
		}
		r = int32(vkCall(pBindBufMem, dev, uintptr(buf), uintptr(mem), 0))
		if r != vkSuccess {
			vkCall(pFreeMem, dev, uintptr(mem), 0)
			vkCall(pDestroyBuf, dev, uintptr(buf), 0)
			return 0, 0, fmt.Errorf("vkBindBufferMemory=%d", r)
		}
		return buf, mem, nil
	}

	uploadBytes := func(mem uint64, data []byte) error {
		var p unsafe.Pointer
		r := int32(vkCall(pMapMem, dev, uintptr(mem), 0, uintptr(len(data)), 0, uintptr(unsafe.Pointer(&p))))
		if r != vkSuccess || p == nil {
			return fmt.Errorf("vkMapMemory=%d", r)
		}
		dst := unsafe.Slice((*byte)(p), len(data))
		copy(dst, data)
		vkCall(pUnmapMem, dev, uintptr(mem))
		return nil
	}

	createImage := func(format, usage, aspect uint32) (uint64, uint64, uint64, error) {
		ci := vkImageCreateInfo{
			SType:         vkSTypeImageCreateInfo,
			ImageType:     vkImageType2D,
			Format:        format,
			Extent:        vkExtent3D{Width: uint32(width), Height: uint32(height), Depth: 1},
			MipLevels:     1,
			ArrayLayers:   1,
			Samples:       vkSampleCount1Bit,
			Tiling:        vkImageTilingOptimal,
			Usage:         usage,
			SharingMode:   vkSharingModeExclusive,
			InitialLayout: vkImageLayoutUndefined,
		}
		var img uint64
		r := int32(vkCall(pCreateImg, dev, uintptr(unsafe.Pointer(&ci)), 0, uintptr(unsafe.Pointer(&img))))
		runtime.KeepAlive(&ci)
		if r != vkSuccess || img == 0 {
			return 0, 0, 0, fmt.Errorf("vkCreateImage=%d img=0x%x", r, img)
		}
		var req vkMemoryRequirements
		vkCall(pGetImgMemReq, dev, uintptr(img), uintptr(unsafe.Pointer(&req)))
		mt, ok := findMemoryType(&memProps, req.MemoryTypeBits, vkMemoryPropertyDeviceLocalBit)
		if !ok {
			mt, ok = findMemoryType(&memProps, req.MemoryTypeBits, 0)
		}
		if !ok {
			vkCall(pDestroyImg, dev, uintptr(img), 0)
			return 0, 0, 0, fmt.Errorf("no matching image memory type")
		}
		mai := vkMemoryAllocateInfo{
			SType:           vkSTypeMemoryAllocateInfo,
			AllocationSize:  req.Size,
			MemoryTypeIndex: mt,
		}
		var mem uint64
		r = int32(vkCall(pAllocMem, dev, uintptr(unsafe.Pointer(&mai)), 0, uintptr(unsafe.Pointer(&mem))))
		runtime.KeepAlive(&mai)
		if r != vkSuccess || mem == 0 {
			vkCall(pDestroyImg, dev, uintptr(img), 0)
			return 0, 0, 0, fmt.Errorf("vkAllocateMemory(img)=%d mem=0x%x", r, mem)
		}
		r = int32(vkCall(pBindImgMem, dev, uintptr(img), uintptr(mem), 0))
		if r != vkSuccess {
			vkCall(pFreeMem, dev, uintptr(mem), 0)
			vkCall(pDestroyImg, dev, uintptr(img), 0)
			return 0, 0, 0, fmt.Errorf("vkBindImageMemory=%d", r)
		}
		vci := vkImageViewCreateInfo{
			SType:    vkSTypeImageViewCreateInfo,
			Image:    img,
			ViewType: vkImageViewType2D,
			Format:   format,
			SubresourceRange: vkImageSubresourceRange{
				AspectMask: aspect,
				LevelCount: 1,
				LayerCount: 1,
			},
		}
		var view uint64
		r = int32(vkCall(pCreateView, dev, uintptr(unsafe.Pointer(&vci)), 0, uintptr(unsafe.Pointer(&view))))
		runtime.KeepAlive(&vci)
		if r != vkSuccess || view == 0 {
			vkCall(pFreeMem, dev, uintptr(mem), 0)
			vkCall(pDestroyImg, dev, uintptr(img), 0)
			return 0, 0, 0, fmt.Errorf("vkCreateImageView=%d view=0x%x", r, view)
		}
		return img, mem, view, nil
	}

	// Collect visible geometry and aligned std140 uniform slabs.
	vp, _ := s.Camera.VulkanViewProjection(float32(width) / float32(height))
	frameStride := alignUpU64(uint64(unsafe.Sizeof(gfx3d.UniformSlab{})), minUBOAlign)
	matStride := alignUpU64(uint64(unsafe.Sizeof(gfx3d.MaterialPBR{})), minUBOAlign)

	type drawRec struct {
		firstVert uint32
		vertCount uint32
		frameOff  uint32
		matOff    uint32
	}
	var vertBytes []byte
	var frameBytes []byte
	var matBytes []byte
	var draws []drawRec
	totalTris := 0
	var vertCursor uint32
	for _, obj := range s.Objects {
		if !obj.Visible || len(obj.Mesh.Vertices) == 0 {
			continue
		}
		vertBytes = append(vertBytes, verticesToBytes(obj.Mesh.Vertices)...)

		fOff := uint32(len(frameBytes))
		mOff := uint32(len(matBytes))
		slab := s.buildFrameUniform(obj, vp)
		fPad := make([]byte, frameStride)
		copy(fPad, uniformSlabToBytes(slab))
		frameBytes = append(frameBytes, fPad...)

		mPad := make([]byte, matStride)
		copy(mPad, materialPBRToBytes(obj.Material.PBR))
		matBytes = append(matBytes, mPad...)

		nv := uint32(len(obj.Mesh.Vertices))
		draws = append(draws, drawRec{firstVert: vertCursor, vertCount: nv, frameOff: fOff, matOff: mOff})
		vertCursor += nv
		totalTris += obj.Mesh.TriangleCount()
	}
	if len(vertBytes) == 0 {
		return nil, fmt.Errorf("scene has no visible vertices")
	}

	hostFlags := uint32(vkMemoryPropertyHostVisibleBit | vkMemoryPropertyHostCoherentBit)
	vBuf, vMem, err := createBuffer(uint64(len(vertBytes)), vkBufferUsageVertexBufferBit, hostFlags)
	if err != nil {
		return nil, err
	}
	defer vkCall(pDestroyBuf, dev, uintptr(vBuf), 0)
	defer vkCall(pFreeMem, dev, uintptr(vMem), 0)
	if err := uploadBytes(vMem, vertBytes); err != nil {
		return nil, err
	}

	fBuf, fMem, err := createBuffer(uint64(len(frameBytes)), vkBufferUsageUniformBufferBit, hostFlags)
	if err != nil {
		return nil, err
	}
	defer vkCall(pDestroyBuf, dev, uintptr(fBuf), 0)
	defer vkCall(pFreeMem, dev, uintptr(fMem), 0)
	if err := uploadBytes(fMem, frameBytes); err != nil {
		return nil, err
	}

	mBuf, mMem, err := createBuffer(uint64(len(matBytes)), vkBufferUsageUniformBufferBit, hostFlags)
	if err != nil {
		return nil, err
	}
	defer vkCall(pDestroyBuf, dev, uintptr(mBuf), 0)
	defer vkCall(pFreeMem, dev, uintptr(mMem), 0)
	if err := uploadBytes(mMem, matBytes); err != nil {
		return nil, err
	}

	readSize := uint64(width * height * 4)
	rBuf, rMem, err := createBuffer(readSize, vkBufferUsageTransferDstBit, hostFlags)
	if err != nil {
		return nil, err
	}
	defer vkCall(pDestroyBuf, dev, uintptr(rBuf), 0)
	defer vkCall(pFreeMem, dev, uintptr(rMem), 0)

	colorImg, colorMem, colorView, err := createImage(vkFormatR8G8B8A8UNorm, vkImageUsageColorAttachmentBit|vkImageUsageTransferSrcBit, vkImageAspectColorBit)
	if err != nil {
		return nil, err
	}
	defer vkCall(pDestroyView, dev, uintptr(colorView), 0)
	defer vkCall(pDestroyImg, dev, uintptr(colorImg), 0)
	defer vkCall(pFreeMem, dev, uintptr(colorMem), 0)

	depthImg, depthMem, depthView, err := createImage(vkFormatD32SFloat, vkImageUsageDepthStencilAttachmentBit, vkImageAspectDepthBit)
	if err != nil {
		return nil, err
	}
	defer vkCall(pDestroyView, dev, uintptr(depthView), 0)
	defer vkCall(pDestroyImg, dev, uintptr(depthImg), 0)
	defer vkCall(pFreeMem, dev, uintptr(depthMem), 0)

	// RenderPass: Attachment 0 = RGBA8 color -> TRANSFER_SRC_OPTIMAL; Attachment 1 = D32 depth.
	atts := [2]vkAttachmentDescription{
		{
			Format:         vkFormatR8G8B8A8UNorm,
			Samples:        vkSampleCount1Bit,
			LoadOp:         vkAttachmentLoadOpClear,
			StoreOp:        vkAttachmentStoreOpStore,
			StencilLoadOp:  vkAttachmentLoadOpDontCare,
			StencilStoreOp: vkAttachmentStoreOpDontCare,
			InitialLayout:  vkImageLayoutUndefined,
			FinalLayout:    vkImageLayoutTransferSrcOptimal,
		},
		{
			Format:         vkFormatD32SFloat,
			Samples:        vkSampleCount1Bit,
			LoadOp:         vkAttachmentLoadOpClear,
			StoreOp:        vkAttachmentStoreOpDontCare,
			StencilLoadOp:  vkAttachmentLoadOpDontCare,
			StencilStoreOp: vkAttachmentStoreOpDontCare,
			InitialLayout:  vkImageLayoutUndefined,
			FinalLayout:    vkImageLayoutDepthStencilAttachmentOptimal,
		},
	}
	colorRef := vkAttachmentReference{Attachment: 0, Layout: vkImageLayoutColorAttachmentOptimal}
	depthRef := vkAttachmentReference{Attachment: 1, Layout: vkImageLayoutDepthStencilAttachmentOptimal}
	subpass := vkSubpassDescription{
		PipelineBindPoint:       vkPipelineBindPointGraphics,
		ColorAttachmentCount:    1,
		PColorAttachments:       uintptr(unsafe.Pointer(&colorRef)),
		PDepthStencilAttachment: uintptr(unsafe.Pointer(&depthRef)),
	}
	dep := vkSubpassDependency{
		SrcSubpass:    vkSubpassExternal,
		DstSubpass:    0,
		SrcStageMask:  vkPipelineStageColorAttachmentOutBit,
		DstStageMask:  vkPipelineStageColorAttachmentOutBit,
		DstAccessMask: vkAccessColorAttachmentWriteBit,
	}
	rpci := vkRenderPassCreateInfo{
		SType:           vkSTypeRenderPassCreateInfo,
		AttachmentCount: 2,
		PAttachments:    uintptr(unsafe.Pointer(&atts[0])),
		SubpassCount:    1,
		PSubpasses:      uintptr(unsafe.Pointer(&subpass)),
		DependencyCount: 1,
		PDependencies:   uintptr(unsafe.Pointer(&dep)),
	}
	var rp uint64
	if r := int32(vkCall(pCreateRP, dev, uintptr(unsafe.Pointer(&rpci)), 0, uintptr(unsafe.Pointer(&rp)))); r != vkSuccess || rp == 0 {
		return nil, fmt.Errorf("vkCreateRenderPass=%d rp=0x%x", r, rp)
	}
	runtime.KeepAlive(&atts)
	runtime.KeepAlive(&colorRef)
	runtime.KeepAlive(&depthRef)
	runtime.KeepAlive(&subpass)
	runtime.KeepAlive(&dep)
	runtime.KeepAlive(&rpci)
	defer vkCall(pDestroyRP, dev, uintptr(rp), 0)

	// Framebuffer.
	fbAtts := [2]uint64{colorView, depthView}
	fbci := vkFramebufferCreateInfo{
		SType:           vkSTypeFramebufferCreateInfo,
		RenderPass:      rp,
		AttachmentCount: 2,
		PAttachments:    uintptr(unsafe.Pointer(&fbAtts[0])),
		Width:           uint32(width),
		Height:          uint32(height),
		Layers:          1,
	}
	var fb uint64
	if r := int32(vkCall(pCreateFB, dev, uintptr(unsafe.Pointer(&fbci)), 0, uintptr(unsafe.Pointer(&fb)))); r != vkSuccess || fb == 0 {
		return nil, fmt.Errorf("vkCreateFramebuffer=%d fb=0x%x", r, fb)
	}
	runtime.KeepAlive(&fbAtts)
	runtime.KeepAlive(&fbci)
	defer vkCall(pDestroyFB, dev, uintptr(fb), 0)

	// Descriptor set layouts (set 0 = FrameUniforms dynamic, set 1 = MaterialUniforms dynamic).
	makeDSL := func(stageFlags uint32) (uint64, error) {
		bind := vkDescriptorSetLayoutBinding{
			Binding:         0,
			DescriptorType:  vkDescriptorTypeUniformBufferDynamic,
			DescriptorCount: 1,
			StageFlags:      stageFlags,
		}
		dci := vkDescriptorSetLayoutCreateInfo{
			SType:        vkSTypeDescriptorSetLayoutCreateInfo,
			BindingCount: 1,
			PBindings:    uintptr(unsafe.Pointer(&bind)),
		}
		var dsl uint64
		r := int32(vkCall(pCreateDSL, dev, uintptr(unsafe.Pointer(&dci)), 0, uintptr(unsafe.Pointer(&dsl))))
		runtime.KeepAlive(&bind)
		runtime.KeepAlive(&dci)
		if r != vkSuccess || dsl == 0 {
			return 0, fmt.Errorf("vkCreateDescriptorSetLayout=%d dsl=0x%x", r, dsl)
		}
		return dsl, nil
	}
	dsl0, err := makeDSL(vkShaderStageVertexBit | vkShaderStageFragmentBit)
	if err != nil {
		return nil, err
	}
	defer vkCall(pDestroyDSL, dev, uintptr(dsl0), 0)
	dsl1, err := makeDSL(vkShaderStageFragmentBit)
	if err != nil {
		return nil, err
	}
	defer vkCall(pDestroyDSL, dev, uintptr(dsl1), 0)

	// Descriptor pool & sets.
	ps := vkDescriptorPoolSize{Type: vkDescriptorTypeUniformBufferDynamic, DescriptorCount: 2}
	dpci := vkDescriptorPoolCreateInfo{
		SType:         vkSTypeDescriptorPoolCreateInfo,
		MaxSets:       2,
		PoolSizeCount: 1,
		PPoolSizes:    uintptr(unsafe.Pointer(&ps)),
	}
	var dpool uint64
	if r := int32(vkCall(pCreateDPool, dev, uintptr(unsafe.Pointer(&dpci)), 0, uintptr(unsafe.Pointer(&dpool)))); r != vkSuccess || dpool == 0 {
		return nil, fmt.Errorf("vkCreateDescriptorPool=%d dpool=0x%x", r, dpool)
	}
	runtime.KeepAlive(&ps)
	runtime.KeepAlive(&dpci)
	defer vkCall(pDestroyDPool, dev, uintptr(dpool), 0)

	dsls := [2]uint64{dsl0, dsl1}
	dsai := vkDescriptorSetAllocateInfo{
		SType:              vkSTypeDescriptorSetAllocateInfo,
		DescriptorPool:     dpool,
		DescriptorSetCount: 2,
		PSetLayouts:        uintptr(unsafe.Pointer(&dsls[0])),
	}
	var dsets [2]uint64
	if r := int32(vkCall(pAllocDS, dev, uintptr(unsafe.Pointer(&dsai)), uintptr(unsafe.Pointer(&dsets[0])))); r != vkSuccess || dsets[0] == 0 || dsets[1] == 0 {
		return nil, fmt.Errorf("vkAllocateDescriptorSets=%d dsets=[0x%x,0x%x]", r, dsets[0], dsets[1])
	}
	runtime.KeepAlive(&dsai)

	bi0 := vkDescriptorBufferInfo{Buffer: fBuf, Offset: 0, Range: uint64(unsafe.Sizeof(gfx3d.UniformSlab{}))}
	bi1 := vkDescriptorBufferInfo{Buffer: mBuf, Offset: 0, Range: uint64(unsafe.Sizeof(gfx3d.MaterialPBR{}))}
	writes := [2]vkWriteDescriptorSet{
		{
			SType:           vkSTypeWriteDescriptorSet,
			DstSet:          dsets[0],
			DstBinding:      0,
			DescriptorCount: 1,
			DescriptorType:  vkDescriptorTypeUniformBufferDynamic,
			PBufferInfo:     uintptr(unsafe.Pointer(&bi0)),
		},
		{
			SType:           vkSTypeWriteDescriptorSet,
			DstSet:          dsets[1],
			DstBinding:      0,
			DescriptorCount: 1,
			DescriptorType:  vkDescriptorTypeUniformBufferDynamic,
			PBufferInfo:     uintptr(unsafe.Pointer(&bi1)),
		},
	}
	vkCall(pUpdateDS, dev, 2, uintptr(unsafe.Pointer(&writes[0])), 0, 0)
	runtime.KeepAlive(&bi0)
	runtime.KeepAlive(&bi1)
	runtime.KeepAlive(&writes)

	// Pipeline layout.
	plci := vkPipelineLayoutCreateInfo{
		SType:          vkSTypePipelineLayoutCreateInfo,
		SetLayoutCount: 2,
		PSetLayouts:    uintptr(unsafe.Pointer(&dsls[0])),
	}
	var pLayout uint64
	if r := int32(vkCall(pCreatePLayout, dev, uintptr(unsafe.Pointer(&plci)), 0, uintptr(unsafe.Pointer(&pLayout)))); r != vkSuccess || pLayout == 0 {
		return nil, fmt.Errorf("vkCreatePipelineLayout=%d layout=0x%x", r, pLayout)
	}
	runtime.KeepAlive(&dsls)
	runtime.KeepAlive(&plci)
	defer vkCall(pDestroyPLayout, dev, uintptr(pLayout), 0)

	// Shader modules.
	makeMod := func(words []uint32) (uint64, error) {
		smci := vkShaderModuleCreateInfo{
			SType:    vkSTypeShaderModuleCreateInfo,
			CodeSize: uintptr(len(words) * 4),
			PCode:    uintptr(unsafe.Pointer(&words[0])),
		}
		var mod uint64
		r := int32(vkCall(pCreateShader, dev, uintptr(unsafe.Pointer(&smci)), 0, uintptr(unsafe.Pointer(&mod))))
		runtime.KeepAlive(words)
		runtime.KeepAlive(&smci)
		if r != vkSuccess || mod == 0 {
			return 0, fmt.Errorf("vkCreateShaderModule=%d mod=0x%x", r, mod)
		}
		return mod, nil
	}
	vsMod, err := makeMod(spv.vertSPV)
	if err != nil {
		return nil, err
	}
	defer vkCall(pDestroyShader, dev, uintptr(vsMod), 0)
	fsMod, err := makeMod(spv.fragSPV)
	if err != nil {
		return nil, err
	}
	defer vkCall(pDestroyShader, dev, uintptr(fsMod), 0)

	// Graphics pipeline.
	entry := cBytes("main")
	stages := [2]vkPipelineShaderStageCreateInfo{
		{SType: vkSTypePipelineShaderStageCreateInfo, Stage: vkShaderStageVertexBit, Module: vsMod, PName: uintptr(unsafe.Pointer(&entry[0]))},
		{SType: vkSTypePipelineShaderStageCreateInfo, Stage: vkShaderStageFragmentBit, Module: fsMod, PName: uintptr(unsafe.Pointer(&entry[0]))},
	}
	bindDesc := vkVertexInputBindingDescription{Binding: 0, Stride: 32, InputRate: vkVertexInputRateVertex}
	attrDescs := [3]vkVertexInputAttributeDescription{
		{Location: 0, Binding: 0, Format: vkFormatR32G32B32SFloat, Offset: 0},
		{Location: 1, Binding: 0, Format: vkFormatR32G32B32SFloat, Offset: 12},
		{Location: 2, Binding: 0, Format: vkFormatR32G32SFloat, Offset: 24},
	}
	vi := vkPipelineVertexInputStateCreateInfo{
		SType:                           vkSTypePipelineVertexInputState,
		VertexBindingDescriptionCount:   1,
		PVertexBindingDescriptions:      uintptr(unsafe.Pointer(&bindDesc)),
		VertexAttributeDescriptionCount: 3,
		PVertexAttributeDescriptions:    uintptr(unsafe.Pointer(&attrDescs[0])),
	}
	ia := vkPipelineInputAssemblyStateCreateInfo{
		SType:    vkSTypePipelineInputAssemblyState,
		Topology: vkPrimitiveTopologyTriList,
	}
	vpState := vkViewport{X: 0, Y: 0, Width: float32(width), Height: float32(height), MinDepth: 0, MaxDepth: 1}
	scissor := vkRect2D{Extent: vkExtent2D{Width: uint32(width), Height: uint32(height)}}
	vps := vkPipelineViewportStateCreateInfo{
		SType:         vkSTypePipelineViewportState,
		ViewportCount: 1,
		PViewports:    uintptr(unsafe.Pointer(&vpState)),
		ScissorCount:  1,
		PScissors:     uintptr(unsafe.Pointer(&scissor)),
	}
	rast := vkPipelineRasterizationStateCreateInfo{
		SType:       vkSTypePipelineRasterizationState,
		PolygonMode: vkPolygonModeFill,
		CullMode:    vkCullModeNone,
		FrontFace:   vkFrontFaceCounterClockwise,
		LineWidth:   1.0,
	}
	ms := vkPipelineMultisampleStateCreateInfo{
		SType:                vkSTypePipelineMultisampleState,
		RasterizationSamples: vkSampleCount1Bit,
	}
	ds := vkPipelineDepthStencilStateCreateInfo{
		SType:            vkSTypePipelineDepthStencilState,
		DepthTestEnable:  vkTrue,
		DepthWriteEnable: vkTrue,
		DepthCompareOp:   vkCompareOpLess,
		MaxDepthBounds:   1.0,
	}
	cba := vkPipelineColorBlendAttachmentState{ColorWriteMask: vkColorComponentRGBA}
	cb := vkPipelineColorBlendStateCreateInfo{
		SType:           vkSTypePipelineColorBlendState,
		AttachmentCount: 1,
		PAttachments:    uintptr(unsafe.Pointer(&cba)),
	}
	gpci := vkGraphicsPipelineCreateInfo{
		SType:               vkSTypeGraphicsPipelineCreateInfo,
		StageCount:          2,
		PStages:             uintptr(unsafe.Pointer(&stages[0])),
		PVertexInputState:   uintptr(unsafe.Pointer(&vi)),
		PInputAssemblyState: uintptr(unsafe.Pointer(&ia)),
		PViewportState:      uintptr(unsafe.Pointer(&vps)),
		PRasterizationState: uintptr(unsafe.Pointer(&rast)),
		PMultisampleState:   uintptr(unsafe.Pointer(&ms)),
		PDepthStencilState:  uintptr(unsafe.Pointer(&ds)),
		PColorBlendState:    uintptr(unsafe.Pointer(&cb)),
		Layout:              pLayout,
		RenderPass:          rp,
	}
	var pipe uint64
	if r := int32(vkCall(pCreateGPipes, dev, 0, 1, uintptr(unsafe.Pointer(&gpci)), 0, uintptr(unsafe.Pointer(&pipe)))); r != vkSuccess || pipe == 0 {
		return nil, fmt.Errorf("vkCreateGraphicsPipelines=%d pipe=0x%x", r, pipe)
	}
	runtime.KeepAlive(entry)
	runtime.KeepAlive(&stages)
	runtime.KeepAlive(&bindDesc)
	runtime.KeepAlive(&attrDescs)
	runtime.KeepAlive(&vi)
	runtime.KeepAlive(&ia)
	runtime.KeepAlive(&vpState)
	runtime.KeepAlive(&scissor)
	runtime.KeepAlive(&vps)
	runtime.KeepAlive(&rast)
	runtime.KeepAlive(&ms)
	runtime.KeepAlive(&ds)
	runtime.KeepAlive(&cba)
	runtime.KeepAlive(&cb)
	runtime.KeepAlive(&gpci)
	defer vkCall(pDestroyPipe, dev, uintptr(pipe), 0)

	// Command pool & buffer.
	cpci := vkCommandPoolCreateInfo{
		SType:            vkSTypeCommandPoolCreateInfo,
		Flags:            vkCommandPoolCreateResetCB,
		QueueFamilyIndex: uint32(gfxFamily),
	}
	var cpool uint64
	if r := int32(vkCall(pCreateCPool, dev, uintptr(unsafe.Pointer(&cpci)), 0, uintptr(unsafe.Pointer(&cpool)))); r != vkSuccess || cpool == 0 {
		return nil, fmt.Errorf("vkCreateCommandPool=%d cpool=0x%x", r, cpool)
	}
	runtime.KeepAlive(&cpci)
	defer vkCall(pDestroyCPool, dev, uintptr(cpool), 0)

	cbai := vkCommandBufferAllocateInfo{
		SType:              vkSTypeCommandBufferAllocateInfo,
		CommandPool:        cpool,
		Level:              vkCommandBufferLevelPrim,
		CommandBufferCount: 1,
	}
	var cmd uintptr
	if r := int32(vkCall(pAllocCB, dev, uintptr(unsafe.Pointer(&cbai)), uintptr(unsafe.Pointer(&cmd)))); r != vkSuccess || cmd == 0 {
		return nil, fmt.Errorf("vkAllocateCommandBuffers=%d cmd=0x%x", r, cmd)
	}
	runtime.KeepAlive(&cbai)

	// Record render pass + copy-to-buffer.
	cbbi := vkCommandBufferBeginInfo{SType: vkSTypeCommandBufferBeginInfo, Flags: vkCmdBufOneTimeSubmit}
	if r := int32(vkCall(pBeginCB, cmd, uintptr(unsafe.Pointer(&cbbi)))); r != vkSuccess {
		return nil, fmt.Errorf("vkBeginCommandBuffer=%d", r)
	}
	runtime.KeepAlive(&cbbi)

	clears := [2][4]uint32{
		{math.Float32bits(s.ClearColor[0]), math.Float32bits(s.ClearColor[1]), math.Float32bits(s.ClearColor[2]), math.Float32bits(s.ClearColor[3])},
		{math.Float32bits(1.0), 0, 0, 0},
	}
	rpbi := vkRenderPassBeginInfo{
		SType:           vkSTypeRenderPassBeginInfo,
		RenderPass:      rp,
		Framebuffer:     fb,
		RenderArea:      scissor,
		ClearValueCount: 2,
		PClearValues:    uintptr(unsafe.Pointer(&clears[0])),
	}
	vkCall(pCmdBeginRP, cmd, uintptr(unsafe.Pointer(&rpbi)), vkSubpassContentsInline)
	vkCall(pCmdBindPipe, cmd, vkPipelineBindPointGraphics, uintptr(pipe))
	vbOffset := uint64(0)
	vkCall(pCmdBindVB, cmd, 0, 1, uintptr(unsafe.Pointer(&vBuf)), uintptr(unsafe.Pointer(&vbOffset)))

	for _, dr := range draws {
		dynOffs := [2]uint32{dr.frameOff, dr.matOff}
		vkCall(pCmdBindDS, cmd, vkPipelineBindPointGraphics, uintptr(pLayout), 0, 2, uintptr(unsafe.Pointer(&dsets[0])), 2, uintptr(unsafe.Pointer(&dynOffs[0])))
		vkCall(pCmdDraw, cmd, uintptr(dr.vertCount), 1, uintptr(dr.firstVert), 0)
		runtime.KeepAlive(&dynOffs)
	}
	vkCall(pCmdEndRP, cmd)
	runtime.KeepAlive(&clears)
	runtime.KeepAlive(&rpbi)
	runtime.KeepAlive(&dsets)
	runtime.KeepAlive(&vbOffset)

	// Transition / visibility barrier for color image readback.
	imgBar := vkImageMemoryBarrier{
		SType:               vkSTypeImageMemoryBarrier,
		SrcAccessMask:       vkAccessColorAttachmentWriteBit,
		DstAccessMask:       vkAccessTransferReadBit,
		OldLayout:           vkImageLayoutTransferSrcOptimal,
		NewLayout:           vkImageLayoutTransferSrcOptimal,
		SrcQueueFamilyIndex: vkQueueFamilyIgnored,
		DstQueueFamilyIndex: vkQueueFamilyIgnored,
		Image:               colorImg,
		SubresourceRange:    vkImageSubresourceRange{AspectMask: vkImageAspectColorBit, LevelCount: 1, LayerCount: 1},
	}
	vkCall(pCmdBarrier, cmd, vkPipelineStageColorAttachmentOutBit, vkPipelineStageTransferBit, 0, 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&imgBar)))
	runtime.KeepAlive(&imgBar)

	region := vkBufferImageCopy{
		ImageSubresource: vkImageSubresourceLayers{AspectMask: vkImageAspectColorBit, LayerCount: 1},
		ImageExtent:      vkExtent3D{Width: uint32(width), Height: uint32(height), Depth: 1},
	}
	vkCall(pCmdCopyImgBuf, cmd, uintptr(colorImg), vkImageLayoutTransferSrcOptimal, uintptr(rBuf), 1, uintptr(unsafe.Pointer(&region)))
	runtime.KeepAlive(&region)

	// Host-read barrier after transfer write.
	type vkMemoryBarrier struct {
		SType         uint32
		_             uint32
		PNext         uintptr
		SrcAccessMask uint32
		DstAccessMask uint32
	}
	mb := vkMemoryBarrier{
		SType:         46, // VK_STRUCTURE_TYPE_MEMORY_BARRIER
		SrcAccessMask: vkAccessTransferWriteBit,
		DstAccessMask: vkAccessHostReadBit,
	}
	vkCall(pCmdBarrier, cmd, vkPipelineStageTransferBit, vkPipelineStageHostBit, 0, 1, uintptr(unsafe.Pointer(&mb)), 0, 0, 0, 0)
	runtime.KeepAlive(&mb)

	if r := int32(vkCall(pEndCB, cmd)); r != vkSuccess {
		return nil, fmt.Errorf("vkEndCommandBuffer=%d", r)
	}

	// Fence + Submit + Wait.
	fci := vkFenceCreateInfo{SType: vkSTypeFenceCreateInfo}
	var fence uint64
	if r := int32(vkCall(pCreateFence, dev, uintptr(unsafe.Pointer(&fci)), 0, uintptr(unsafe.Pointer(&fence)))); r != vkSuccess || fence == 0 {
		return nil, fmt.Errorf("vkCreateFence=%d fence=0x%x", r, fence)
	}
	runtime.KeepAlive(&fci)
	defer vkCall(pDestroyFence, dev, uintptr(fence), 0)

	si := vkSubmitInfo{
		SType:              vkSTypeSubmitInfo,
		CommandBufferCount: 1,
		PCommandBuffers:    uintptr(unsafe.Pointer(&cmd)),
	}
	if r := int32(vkCall(pQueueSubmit, queue, 1, uintptr(unsafe.Pointer(&si)), uintptr(fence))); r != vkSuccess {
		return nil, fmt.Errorf("vkQueueSubmit=%d", r)
	}
	runtime.KeepAlive(&si)

	if r := int32(vkCall(pWaitFences, dev, 1, uintptr(unsafe.Pointer(&fence)), vkTrue, ^uintptr(0))); r != vkSuccess {
		return nil, fmt.Errorf("vkWaitForFences=%d", r)
	}

	// Read back RGBA8 framebuffer pixels.
	var pData unsafe.Pointer
	if r := int32(vkCall(pMapMem, dev, uintptr(rMem), 0, uintptr(readSize), 0, uintptr(unsafe.Pointer(&pData)))); r != vkSuccess || pData == nil {
		return nil, fmt.Errorf("vkMapMemory(readback)=%d", r)
	}
	pixels := make([]byte, readSize)
	copy(pixels, unsafe.Slice((*byte)(pData), readSize))
	vkCall(pUnmapMem, dev, uintptr(rMem))

	devTypeStr := "other"
	switch info.DeviceType {
	case vkPhysicalDeviceTypeDiscreteGPU:
		devTypeStr = "discrete_gpu"
	case vkPhysicalDeviceTypeIntegratedGPU:
		devTypeStr = "integrated_gpu"
	case vkPhysicalDeviceTypeCPU:
		devTypeStr = "cpu"
	}
	f := &RenderFrame{
		Backend:     BackendVulkan,
		DeviceName:  info.Name,
		DriverInfo:  fmt.Sprintf("type=%s api=%d.%d.%d vendor=0x%04x device=0x%04x", devTypeStr, info.APIVersion>>22, (info.APIVersion>>12)&0x3ff, info.APIVersion&0xfff, info.VendorID, info.DeviceID),
		Width:       width,
		Height:      height,
		Pixels:      pixels,
		FrameTimeMs: float64(time.Since(t0).Microseconds()) / 1000.0,
		DrawCalls:   len(draws),
		Triangles:   totalTris,
	}
	return finalizeFrame(f, s.ClearColor), nil
}
