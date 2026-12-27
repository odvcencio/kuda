//go:build linux && amd64 && !kuda_static

package scene3d

import "unsafe"

// Exact Linux amd64 Vulkan 1.3 C ABI structures and constants verified against
// /usr/include/vulkan/vulkan_core.h.

const (
	vkSuccess = 0

	vkAPIVersion1_2 = (1 << 22) | (2 << 12) | 0

	vkSTypeApplicationInfo                = 0
	vkSTypeInstanceCreateInfo             = 1
	vkSTypeDeviceQueueCreateInfo          = 2
	vkSTypeDeviceCreateInfo               = 3
	vkSTypeSubmitInfo                     = 4
	vkSTypeMemoryAllocateInfo             = 5
	vkSTypeFenceCreateInfo                = 8
	vkSTypeBufferCreateInfo               = 12
	vkSTypeImageCreateInfo                = 14
	vkSTypeImageViewCreateInfo            = 15
	vkSTypeShaderModuleCreateInfo         = 16
	vkSTypePipelineShaderStageCreateInfo  = 18
	vkSTypePipelineVertexInputState       = 19
	vkSTypePipelineInputAssemblyState     = 20
	vkSTypePipelineViewportState          = 22
	vkSTypePipelineRasterizationState     = 23
	vkSTypePipelineMultisampleState       = 24
	vkSTypePipelineDepthStencilState      = 25
	vkSTypePipelineColorBlendState        = 26
	vkSTypeGraphicsPipelineCreateInfo     = 28
	vkSTypePipelineLayoutCreateInfo       = 30
	vkSTypeDescriptorSetLayoutCreateInfo  = 32
	vkSTypeDescriptorPoolCreateInfo       = 33
	vkSTypeDescriptorSetAllocateInfo      = 34
	vkSTypeWriteDescriptorSet             = 35
	vkSTypeFramebufferCreateInfo          = 37
	vkSTypeRenderPassCreateInfo           = 38
	vkSTypeCommandPoolCreateInfo          = 39
	vkSTypeCommandBufferAllocateInfo      = 40
	vkSTypeCommandBufferBeginInfo         = 42
	vkSTypeRenderPassBeginInfo            = 43
	vkSTypeImageMemoryBarrier             = 45
	vkSTypeMemoryBarrier                  = 46

	vkPhysicalDeviceTypeIntegratedGPU = 1
	vkPhysicalDeviceTypeDiscreteGPU   = 2
	vkPhysicalDeviceTypeCPU           = 4

	vkQueueGraphicsBit = 0x1

	vkFormatR8G8B8A8UNorm   = 37
	vkFormatR32G32SFloat    = 103
	vkFormatR32G32B32SFloat = 106
	vkFormatD32SFloat       = 126

	vkImageType2D        = 1
	vkImageViewType2D    = 1
	vkImageTilingOptimal = 0

	vkImageUsageTransferSrcBit            = 0x01
	vkImageUsageColorAttachmentBit        = 0x10
	vkImageUsageDepthStencilAttachmentBit = 0x20

	vkImageAspectColorBit = 0x1
	vkImageAspectDepthBit = 0x2

	vkImageLayoutUndefined                       = 0
	vkImageLayoutColorAttachmentOptimal          = 2
	vkImageLayoutDepthStencilAttachmentOptimal   = 3
	vkImageLayoutTransferSrcOptimal              = 6

	vkSharingModeExclusive = 0
	vkSampleCount1Bit      = 1

	vkAttachmentLoadOpClear     = 1
	vkAttachmentLoadOpDontCare  = 2
	vkAttachmentStoreOpStore    = 0
	vkAttachmentStoreOpDontCare = 1

	vkPipelineBindPointGraphics = 0
	vkSubpassExternal           = 0xffffffff

	vkBufferUsageTransferDstBit   = 0x02
	vkBufferUsageUniformBufferBit = 0x10
	vkBufferUsageVertexBufferBit  = 0x80

	vkMemoryPropertyDeviceLocalBit  = 0x01
	vkMemoryPropertyHostVisibleBit  = 0x02
	vkMemoryPropertyHostCoherentBit = 0x04

	vkShaderStageVertexBit   = 0x01
	vkShaderStageFragmentBit = 0x10

	vkDescriptorTypeUniformBufferDynamic = 8

	vkVertexInputRateVertex       = 0
	vkPrimitiveTopologyTriList    = 3
	vkPolygonModeFill             = 0
	vkCullModeNone                = 0
	vkFrontFaceCounterClockwise   = 0
	vkCompareOpLess               = 1
	vkColorComponentRGBA          = 0xF

	vkCommandPoolCreateResetCB = 0x2
	vkCommandBufferLevelPrim   = 0
	vkCmdBufOneTimeSubmit      = 0x1
	vkSubpassContentsInline    = 0

	vkPipelineStageColorAttachmentOutBit = 0x00000400
	vkPipelineStageTransferBit           = 0x00001000
	vkPipelineStageHostBit               = 0x00004000

	vkAccessColorAttachmentWriteBit = 0x00000100
	vkAccessTransferReadBit         = 0x00000800
	vkAccessTransferWriteBit        = 0x00001000
	vkAccessHostReadBit             = 0x00002000

	vkQueueFamilyIgnored = 0xffffffff
	vkTrue               = 1
	vkFalse              = 0
)

type vkApplicationInfo struct {
	SType              uint32
	_                  uint32
	PNext              uintptr
	PApplicationName   uintptr
	ApplicationVersion uint32
	_                  uint32
	PEngineName        uintptr
	EngineVersion      uint32
	APIVersion         uint32
}

type vkInstanceCreateInfo struct {
	SType                   uint32
	_                       uint32
	PNext                   uintptr
	Flags                   uint32
	_                       uint32
	PApplicationInfo        uintptr
	EnabledLayerCount       uint32
	_                       uint32
	PpEnabledLayerNames     uintptr
	EnabledExtensionCount   uint32
	_                       uint32
	PpEnabledExtensionNames uintptr
}

type vkDeviceQueueCreateInfo struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	Flags            uint32
	QueueFamilyIndex uint32
	QueueCount       uint32
	_                uint32
	PQueuePriorities uintptr
}

type vkDeviceCreateInfo struct {
	SType                   uint32
	_                       uint32
	PNext                   uintptr
	Flags                   uint32
	QueueCreateInfoCount    uint32
	PQueueCreateInfos       uintptr
	EnabledLayerCount       uint32
	_                       uint32
	PpEnabledLayerNames     uintptr
	EnabledExtensionCount   uint32
	_                       uint32
	PpEnabledExtensionNames uintptr
	PEnabledFeatures        uintptr
}

type vkQueueFamilyProperties struct {
	QueueFlags                  uint32
	QueueCount                  uint32
	TimestampValidBits          uint32
	MinImageTransferGranularity [3]uint32
}

type vkMemoryType struct {
	PropertyFlags uint32
	HeapIndex     uint32
}

type vkPhysicalDeviceMemoryProperties struct {
	MemoryTypeCount uint32
	MemoryTypes     [32]vkMemoryType
	MemoryHeapCount uint32
	MemoryHeaps     [16][16]byte
}

type vkMemoryRequirements struct {
	Size           uint64
	Alignment      uint64
	MemoryTypeBits uint32
	_              uint32
}

type vkMemoryAllocateInfo struct {
	SType           uint32
	_               uint32
	PNext           uintptr
	AllocationSize  uint64
	MemoryTypeIndex uint32
	_               uint32
}

type vkBufferCreateInfo struct {
	SType                 uint32
	_                     uint32
	PNext                 uintptr
	Flags                 uint32
	_                     uint32
	Size                  uint64
	Usage                 uint32
	SharingMode           uint32
	QueueFamilyIndexCount uint32
	_                     uint32
	PQueueFamilyIndices   uintptr
}

type vkExtent3D struct {
	Width  uint32
	Height uint32
	Depth  uint32
}

type vkImageCreateInfo struct {
	SType                 uint32
	_                     uint32
	PNext                 uintptr
	Flags                 uint32
	ImageType             uint32
	Format                uint32
	Extent                vkExtent3D
	MipLevels             uint32
	ArrayLayers           uint32
	Samples               uint32
	Tiling                uint32
	Usage                 uint32
	SharingMode           uint32
	QueueFamilyIndexCount uint32
	_                     uint32
	PQueueFamilyIndices   uintptr
	InitialLayout         uint32
	_                     uint32
}

type vkComponentMapping struct {
	R, G, B, A uint32
}

type vkImageSubresourceRange struct {
	AspectMask     uint32
	BaseMipLevel   uint32
	LevelCount     uint32
	BaseArrayLayer uint32
	LayerCount     uint32
}

type vkImageViewCreateInfo struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	Flags            uint32
	_                uint32
	Image            uint64
	ViewType         uint32
	Format           uint32
	Components       vkComponentMapping
	SubresourceRange vkImageSubresourceRange
	_                uint32
}

type vkShaderModuleCreateInfo struct {
	SType    uint32
	_        uint32
	PNext    uintptr
	Flags    uint32
	_        uint32
	CodeSize uintptr
	PCode    uintptr
}

type vkDescriptorSetLayoutBinding struct {
	Binding            uint32
	DescriptorType     uint32
	DescriptorCount    uint32
	StageFlags         uint32
	PImmutableSamplers uintptr
}

type vkDescriptorSetLayoutCreateInfo struct {
	SType        uint32
	_            uint32
	PNext        uintptr
	Flags        uint32
	BindingCount uint32
	PBindings    uintptr
}

type vkDescriptorPoolSize struct {
	Type            uint32
	DescriptorCount uint32
}

type vkDescriptorPoolCreateInfo struct {
	SType         uint32
	_             uint32
	PNext         uintptr
	Flags         uint32
	MaxSets       uint32
	PoolSizeCount uint32
	_             uint32
	PPoolSizes    uintptr
}

type vkDescriptorSetAllocateInfo struct {
	SType              uint32
	_                  uint32
	PNext              uintptr
	DescriptorPool     uint64
	DescriptorSetCount uint32
	_                  uint32
	PSetLayouts        uintptr
}

type vkDescriptorBufferInfo struct {
	Buffer uint64
	Offset uint64
	Range  uint64
}

type vkWriteDescriptorSet struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	DstSet           uint64
	DstBinding       uint32
	DstArrayElement  uint32
	DescriptorCount  uint32
	DescriptorType   uint32
	PImageInfo       uintptr
	PBufferInfo      uintptr
	PTexelBufferView uintptr
}

type vkPipelineLayoutCreateInfo struct {
	SType                  uint32
	_                      uint32
	PNext                  uintptr
	Flags                  uint32
	SetLayoutCount         uint32
	PSetLayouts            uintptr
	PushConstantRangeCount uint32
	_                      uint32
	PPushConstantRanges    uintptr
}

type vkAttachmentDescription struct {
	Flags          uint32
	Format         uint32
	Samples        uint32
	LoadOp         uint32
	StoreOp        uint32
	StencilLoadOp  uint32
	StencilStoreOp uint32
	InitialLayout  uint32
	FinalLayout    uint32
}

type vkAttachmentReference struct {
	Attachment uint32
	Layout     uint32
}

type vkSubpassDescription struct {
	Flags                   uint32
	PipelineBindPoint       uint32
	InputAttachmentCount    uint32
	_                       uint32
	PInputAttachments       uintptr
	ColorAttachmentCount    uint32
	_                       uint32
	PColorAttachments       uintptr
	PResolveAttachments     uintptr
	PDepthStencilAttachment uintptr
	PreserveAttachmentCount uint32
	_                       uint32
	PPreserveAttachments    uintptr
}

type vkSubpassDependency struct {
	SrcSubpass      uint32
	DstSubpass      uint32
	SrcStageMask    uint32
	DstStageMask    uint32
	SrcAccessMask   uint32
	DstAccessMask   uint32
	DependencyFlags uint32
}

type vkRenderPassCreateInfo struct {
	SType           uint32
	_               uint32
	PNext           uintptr
	Flags           uint32
	AttachmentCount uint32
	PAttachments    uintptr
	SubpassCount    uint32
	_               uint32
	PSubpasses      uintptr
	DependencyCount uint32
	_               uint32
	PDependencies   uintptr
}

type vkPipelineShaderStageCreateInfo struct {
	SType               uint32
	_                   uint32
	PNext               uintptr
	Flags               uint32
	Stage               uint32
	Module              uint64
	PName               uintptr
	PSpecializationInfo uintptr
}

type vkVertexInputBindingDescription struct {
	Binding   uint32
	Stride    uint32
	InputRate uint32
}

type vkVertexInputAttributeDescription struct {
	Location uint32
	Binding  uint32
	Format   uint32
	Offset   uint32
}

type vkPipelineVertexInputStateCreateInfo struct {
	SType                           uint32
	_                               uint32
	PNext                           uintptr
	Flags                           uint32
	VertexBindingDescriptionCount   uint32
	PVertexBindingDescriptions      uintptr
	VertexAttributeDescriptionCount uint32
	_                               uint32
	PVertexAttributeDescriptions    uintptr
}

type vkPipelineInputAssemblyStateCreateInfo struct {
	SType                  uint32
	_                      uint32
	PNext                  uintptr
	Flags                  uint32
	Topology               uint32
	PrimitiveRestartEnable uint32
	_                      uint32
}

type vkViewport struct {
	X, Y, Width, Height, MinDepth, MaxDepth float32
}

type vkOffset2D struct {
	X, Y int32
}

type vkExtent2D struct {
	Width, Height uint32
}

type vkRect2D struct {
	Offset vkOffset2D
	Extent vkExtent2D
}

type vkPipelineViewportStateCreateInfo struct {
	SType         uint32
	_             uint32
	PNext         uintptr
	Flags         uint32
	ViewportCount uint32
	PViewports    uintptr
	ScissorCount  uint32
	_             uint32
	PScissors     uintptr
}

type vkPipelineRasterizationStateCreateInfo struct {
	SType                   uint32
	_                       uint32
	PNext                   uintptr
	Flags                   uint32
	DepthClampEnable        uint32
	RasterizerDiscardEnable uint32
	PolygonMode             uint32
	CullMode                uint32
	FrontFace               uint32
	DepthBiasEnable         uint32
	DepthBiasConstantFactor float32
	DepthBiasClamp          float32
	DepthBiasSlopeFactor    float32
	LineWidth               float32
	_                       uint32
}

type vkPipelineMultisampleStateCreateInfo struct {
	SType                 uint32
	_                     uint32
	PNext                 uintptr
	Flags                 uint32
	RasterizationSamples  uint32
	SampleShadingEnable   uint32
	MinSampleShading      float32
	PSampleMask           uintptr
	AlphaToCoverageEnable uint32
	AlphaToOneEnable      uint32
}

type vkStencilOpState struct {
	FailOp, PassOp, DepthFailOp, CompareOp, CompareMask, WriteMask, Reference uint32
}

type vkPipelineDepthStencilStateCreateInfo struct {
	SType                 uint32
	_                     uint32
	PNext                 uintptr
	Flags                 uint32
	DepthTestEnable       uint32
	DepthWriteEnable      uint32
	DepthCompareOp        uint32
	DepthBoundsTestEnable uint32
	StencilTestEnable     uint32
	Front                 vkStencilOpState
	Back                  vkStencilOpState
	MinDepthBounds        float32
	MaxDepthBounds        float32
}

type vkPipelineColorBlendAttachmentState struct {
	BlendEnable         uint32
	SrcColorBlendFactor uint32
	DstColorBlendFactor uint32
	ColorBlendOp        uint32
	SrcAlphaBlendFactor uint32
	DstAlphaBlendFactor uint32
	AlphaBlendOp        uint32
	ColorWriteMask      uint32
}

type vkPipelineColorBlendStateCreateInfo struct {
	SType           uint32
	_               uint32
	PNext           uintptr
	Flags           uint32
	LogicOpEnable   uint32
	LogicOp         uint32
	AttachmentCount uint32
	PAttachments    uintptr
	BlendConstants  [4]float32
}

type vkGraphicsPipelineCreateInfo struct {
	SType               uint32
	_                   uint32
	PNext               uintptr
	Flags               uint32
	StageCount          uint32
	PStages             uintptr
	PVertexInputState   uintptr
	PInputAssemblyState uintptr
	PTessellationState  uintptr
	PViewportState      uintptr
	PRasterizationState uintptr
	PMultisampleState   uintptr
	PDepthStencilState  uintptr
	PColorBlendState    uintptr
	PDynamicState       uintptr
	Layout              uint64
	RenderPass          uint64
	Subpass             uint32
	_                   uint32
	BasePipelineHandle  uint64
	BasePipelineIndex   int32
	_                   uint32
}

type vkFramebufferCreateInfo struct {
	SType           uint32
	_               uint32
	PNext           uintptr
	Flags           uint32
	_               uint32
	RenderPass      uint64
	AttachmentCount uint32
	_               uint32
	PAttachments    uintptr
	Width           uint32
	Height          uint32
	Layers          uint32
	_               uint32
}

type vkCommandPoolCreateInfo struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	Flags            uint32
	QueueFamilyIndex uint32
}

type vkCommandBufferAllocateInfo struct {
	SType              uint32
	_                  uint32
	PNext              uintptr
	CommandPool        uint64
	Level              uint32
	CommandBufferCount uint32
}

type vkCommandBufferBeginInfo struct {
	SType            uint32
	_                uint32
	PNext            uintptr
	Flags            uint32
	_                uint32
	PInheritanceInfo uintptr
}

type vkRenderPassBeginInfo struct {
	SType           uint32
	_               uint32
	PNext           uintptr
	RenderPass      uint64
	Framebuffer     uint64
	RenderArea      vkRect2D
	ClearValueCount uint32
	_               uint32
	PClearValues    uintptr
}

type vkImageSubresourceLayers struct {
	AspectMask     uint32
	MipLevel       uint32
	BaseArrayLayer uint32
	LayerCount     uint32
}

type vkOffset3D struct {
	X, Y, Z int32
}

type vkBufferImageCopy struct {
	BufferOffset      uint64
	BufferRowLength   uint32
	BufferImageHeight uint32
	ImageSubresource  vkImageSubresourceLayers
	ImageOffset       vkOffset3D
	ImageExtent       vkExtent3D
}

type vkImageMemoryBarrier struct {
	SType               uint32
	_                   uint32
	PNext               uintptr
	SrcAccessMask       uint32
	DstAccessMask       uint32
	OldLayout           uint32
	NewLayout           uint32
	SrcQueueFamilyIndex uint32
	DstQueueFamilyIndex uint32
	Image               uint64
	SubresourceRange    vkImageSubresourceRange
	_                   uint32
}

type vkSubmitInfo struct {
	SType                uint32
	_                    uint32
	PNext                uintptr
	WaitSemaphoreCount   uint32
	_                    uint32
	PWaitSemaphores      uintptr
	PWaitDstStageMask    uintptr
	CommandBufferCount   uint32
	_                    uint32
	PCommandBuffers      uintptr
	SignalSemaphoreCount uint32
	_                    uint32
	PSignalSemaphores    uintptr
}

type vkFenceCreateInfo struct {
	SType uint32
	_     uint32
	PNext uintptr
	Flags uint32
	_     uint32
}

// Compile-time struct size locks verified against /usr/include/vulkan/vulkan_core.h.
const (
	_ = uint(unsafe.Sizeof(vkApplicationInfo{}) - 48)
	_ = uint(48 - unsafe.Sizeof(vkApplicationInfo{}))
	_ = uint(unsafe.Sizeof(vkInstanceCreateInfo{}) - 64)
	_ = uint(64 - unsafe.Sizeof(vkInstanceCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkDeviceQueueCreateInfo{}) - 40)
	_ = uint(40 - unsafe.Sizeof(vkDeviceQueueCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkDeviceCreateInfo{}) - 72)
	_ = uint(72 - unsafe.Sizeof(vkDeviceCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkQueueFamilyProperties{}) - 24)
	_ = uint(24 - unsafe.Sizeof(vkQueueFamilyProperties{}))
	_ = uint(unsafe.Sizeof(vkPhysicalDeviceMemoryProperties{}) - 520)
	_ = uint(520 - unsafe.Sizeof(vkPhysicalDeviceMemoryProperties{}))
	_ = uint(unsafe.Sizeof(vkMemoryRequirements{}) - 24)
	_ = uint(24 - unsafe.Sizeof(vkMemoryRequirements{}))
	_ = uint(unsafe.Sizeof(vkMemoryAllocateInfo{}) - 32)
	_ = uint(32 - unsafe.Sizeof(vkMemoryAllocateInfo{}))
	_ = uint(unsafe.Sizeof(vkBufferCreateInfo{}) - 56)
	_ = uint(56 - unsafe.Sizeof(vkBufferCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkImageCreateInfo{}) - 88)
	_ = uint(88 - unsafe.Sizeof(vkImageCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkImageViewCreateInfo{}) - 80)
	_ = uint(80 - unsafe.Sizeof(vkImageViewCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkShaderModuleCreateInfo{}) - 40)
	_ = uint(40 - unsafe.Sizeof(vkShaderModuleCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkDescriptorSetLayoutBinding{}) - 24)
	_ = uint(24 - unsafe.Sizeof(vkDescriptorSetLayoutBinding{}))
	_ = uint(unsafe.Sizeof(vkDescriptorSetLayoutCreateInfo{}) - 32)
	_ = uint(32 - unsafe.Sizeof(vkDescriptorSetLayoutCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkDescriptorPoolSize{}) - 8)
	_ = uint(8 - unsafe.Sizeof(vkDescriptorPoolSize{}))
	_ = uint(unsafe.Sizeof(vkDescriptorPoolCreateInfo{}) - 40)
	_ = uint(40 - unsafe.Sizeof(vkDescriptorPoolCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkDescriptorSetAllocateInfo{}) - 40)
	_ = uint(40 - unsafe.Sizeof(vkDescriptorSetAllocateInfo{}))
	_ = uint(unsafe.Sizeof(vkDescriptorBufferInfo{}) - 24)
	_ = uint(24 - unsafe.Sizeof(vkDescriptorBufferInfo{}))
	_ = uint(unsafe.Sizeof(vkWriteDescriptorSet{}) - 64)
	_ = uint(64 - unsafe.Sizeof(vkWriteDescriptorSet{}))
	_ = uint(unsafe.Sizeof(vkPipelineLayoutCreateInfo{}) - 48)
	_ = uint(48 - unsafe.Sizeof(vkPipelineLayoutCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkAttachmentDescription{}) - 36)
	_ = uint(36 - unsafe.Sizeof(vkAttachmentDescription{}))
	_ = uint(unsafe.Sizeof(vkSubpassDescription{}) - 72)
	_ = uint(72 - unsafe.Sizeof(vkSubpassDescription{}))
	_ = uint(unsafe.Sizeof(vkSubpassDependency{}) - 28)
	_ = uint(28 - unsafe.Sizeof(vkSubpassDependency{}))
	_ = uint(unsafe.Sizeof(vkRenderPassCreateInfo{}) - 64)
	_ = uint(64 - unsafe.Sizeof(vkRenderPassCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkPipelineShaderStageCreateInfo{}) - 48)
	_ = uint(48 - unsafe.Sizeof(vkPipelineShaderStageCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkVertexInputBindingDescription{}) - 12)
	_ = uint(12 - unsafe.Sizeof(vkVertexInputBindingDescription{}))
	_ = uint(unsafe.Sizeof(vkVertexInputAttributeDescription{}) - 16)
	_ = uint(16 - unsafe.Sizeof(vkVertexInputAttributeDescription{}))
	_ = uint(unsafe.Sizeof(vkPipelineVertexInputStateCreateInfo{}) - 48)
	_ = uint(48 - unsafe.Sizeof(vkPipelineVertexInputStateCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkPipelineInputAssemblyStateCreateInfo{}) - 32)
	_ = uint(32 - unsafe.Sizeof(vkPipelineInputAssemblyStateCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkViewport{}) - 24)
	_ = uint(24 - unsafe.Sizeof(vkViewport{}))
	_ = uint(unsafe.Sizeof(vkRect2D{}) - 16)
	_ = uint(16 - unsafe.Sizeof(vkRect2D{}))
	_ = uint(unsafe.Sizeof(vkPipelineViewportStateCreateInfo{}) - 48)
	_ = uint(48 - unsafe.Sizeof(vkPipelineViewportStateCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkPipelineRasterizationStateCreateInfo{}) - 64)
	_ = uint(64 - unsafe.Sizeof(vkPipelineRasterizationStateCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkPipelineMultisampleStateCreateInfo{}) - 48)
	_ = uint(48 - unsafe.Sizeof(vkPipelineMultisampleStateCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkPipelineDepthStencilStateCreateInfo{}) - 104)
	_ = uint(104 - unsafe.Sizeof(vkPipelineDepthStencilStateCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkPipelineColorBlendAttachmentState{}) - 32)
	_ = uint(32 - unsafe.Sizeof(vkPipelineColorBlendAttachmentState{}))
	_ = uint(unsafe.Sizeof(vkPipelineColorBlendStateCreateInfo{}) - 56)
	_ = uint(56 - unsafe.Sizeof(vkPipelineColorBlendStateCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkGraphicsPipelineCreateInfo{}) - 144)
	_ = uint(144 - unsafe.Sizeof(vkGraphicsPipelineCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkFramebufferCreateInfo{}) - 64)
	_ = uint(64 - unsafe.Sizeof(vkFramebufferCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkCommandPoolCreateInfo{}) - 24)
	_ = uint(24 - unsafe.Sizeof(vkCommandPoolCreateInfo{}))
	_ = uint(unsafe.Sizeof(vkCommandBufferAllocateInfo{}) - 32)
	_ = uint(32 - unsafe.Sizeof(vkCommandBufferAllocateInfo{}))
	_ = uint(unsafe.Sizeof(vkCommandBufferBeginInfo{}) - 32)
	_ = uint(32 - unsafe.Sizeof(vkCommandBufferBeginInfo{}))
	_ = uint(unsafe.Sizeof(vkRenderPassBeginInfo{}) - 64)
	_ = uint(64 - unsafe.Sizeof(vkRenderPassBeginInfo{}))
	_ = uint(unsafe.Sizeof(vkBufferImageCopy{}) - 56)
	_ = uint(56 - unsafe.Sizeof(vkBufferImageCopy{}))
	_ = uint(unsafe.Sizeof(vkImageMemoryBarrier{}) - 72)
	_ = uint(72 - unsafe.Sizeof(vkImageMemoryBarrier{}))
	_ = uint(unsafe.Sizeof(vkSubmitInfo{}) - 72)
	_ = uint(72 - unsafe.Sizeof(vkSubmitInfo{}))
	_ = uint(unsafe.Sizeof(vkFenceCreateInfo{}) - 24)
	_ = uint(24 - unsafe.Sizeof(vkFenceCreateInfo{}))
)
