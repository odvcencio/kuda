package ir

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAssignTaskIDs(t *testing.T) {
	tasks := []*TaskSpec{{Name: "Zulu"}, {Name: "Alpha"}}
	for range 2 {
		AssignTaskIDs(tasks)
		if tasks[0].Name != "Alpha" || tasks[0].FnTableID != 1 || tasks[1].Name != "Zulu" || tasks[1].FnTableID != 2 {
			t.Fatal("unstable task table")
		}
	}
}

func TestTaskFreeJSON(t *testing.T) {
	m := NewModule("app")
	m.Funcs = []*Func{{Name: "main"}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"tasks", "uses_dict", "code_digest", "task", "step_key"} {
		if strings.Contains(string(b), `"`+key+`":`) {
			t.Fatalf("unexpected %s in %s", key, b)
		}
	}
}
