package task

import (
	"reflect"
	"strings"
	"testing"
)

func TestOrderRunsSharedRequirementsOnceAndReportsCycles(t *testing.T) {
	tasks := map[string][]string{"prepare": {"true"}, "build": {"true"}, "lint": {"true"}, "test": {"true"}}
	needs := map[string][]string{"build": {"prepare"}, "lint": {"prepare"}, "test": {"build", "lint"}}
	order, err := Order(tasks, needs, []string{"test"})
	if err != nil || !reflect.DeepEqual(order, []string{"prepare", "build", "lint", "test"}) {
		t.Fatalf("execution order %v, error %v", order, err)
	}
	needs["prepare"] = []string{"test"}
	if _, err := Order(tasks, needs, []string{"test"}); err == nil || !strings.Contains(err.Error(), "test -> build -> prepare -> test") {
		t.Fatalf("wrong cycle error: %v", err)
	}
	needs["prepare"] = []string{"missing"}
	if _, err := Order(tasks, needs, []string{"test"}); err == nil || !strings.Contains(err.Error(), `"prepare" depends on unknown task "missing"`) {
		t.Fatalf("wrong missing dependency error: %v", err)
	}
}
