package ir

import "sort"

// TaskBudget follows the seven KDT1 uint64 slots at byte offsets 56 through 104.
type TaskBudget struct {
	ArenaBytes     uint64 `json:"arena_bytes"`
	MaxThreads     uint64 `json:"max_threads"`
	DiskWriteBytes uint64 `json:"disk_write_bytes"`
	StackBytes     uint64 `json:"stack_bytes"`
	AllocBytes     uint64 `json:"alloc_bytes"`
	MaxSteps       uint64 `json:"max_steps"`
	TimeoutMillis  uint64 `json:"timeout_millis"`
}

type TaskField struct {
	Name   string `json:"name"`
	Offset uint32 `json:"offset"`
	Size   uint32 `json:"size"`
	Align  uint32 `json:"align"`
	Type   Type   `json:"type"`
}

type TaskSpec struct {
	FnTableID uint32      `json:"fn_table_id"`
	Name      string      `json:"name"`
	EnvType   Type        `json:"env_type"`
	EnvSize   uint32      `json:"env_size"`
	EnvAlign  uint32      `json:"env_align"`
	EnvFields []TaskField `json:"env_fields"`
	RetType   Type        `json:"ret_type"`
	RetSize   uint32      `json:"ret_size"`
	Uses      []string    `json:"uses,omitempty"`
	UsesMask  uint64      `json:"uses_mask"`
	Budget    TaskBudget  `json:"budget"`
	SourcePos Pos         `json:"source_pos"`
}

// AssignTaskIDs orders entries by canonical function name and reserves ID zero.
func AssignTaskIDs(tasks []*TaskSpec) {
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].Name < tasks[j].Name })
	for i, t := range tasks {
		t.FnTableID = uint32(i + 1)
	}
}

const ParFoldLeafSize = 256

// ParFoldPlan describes a pure slice or array fold. Combine adjacent leaves
// left to right at each level, carrying an odd final leaf to the next level.
type ParFoldPlan struct {
	Input    Type   `json:"input"`
	Reducer  string `json:"reducer"`
	LeafSize uint32 `json:"leaf_size"` // ParFoldLeafSize
}
