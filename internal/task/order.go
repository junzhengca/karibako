package task

import (
	"fmt"
	"slices"
	"strings"
)

// ChainGuard is a saved argv prefix that makes an earlier CLI fail closed
// instead of running a dependency-managed command without its prerequisites.
const ChainGuard = "task-chain-guard"

// Order returns a stable post-order traversal. Dependencies for each task are
// visited in declaration order and each name appears at most once.
func Order(tasks map[string][]string, needs map[string][]string, targets []string) ([]string, error) {
	var order, stack []string
	done := make(map[string]bool)
	active := make(map[string]int)
	var visit func(string) error
	visit = func(name string) error {
		if done[name] {
			return nil
		}
		if start, cyclic := active[name]; cyclic {
			cycle := append(slices.Clone(stack[start:]), name)
			return fmt.Errorf("task dependency cycle: %s", strings.Join(cycle, " -> "))
		}
		if _, exists := tasks[name]; !exists {
			if len(stack) > 0 {
				return fmt.Errorf("task %q depends on unknown task %q", stack[len(stack)-1], name)
			}
			return fmt.Errorf("unknown task %q", name)
		}
		active[name] = len(stack)
		stack = append(stack, name)
		for _, dependency := range needs[name] {
			if err := visit(dependency); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		delete(active, name)
		done[name] = true
		order = append(order, name)
		return nil
	}
	for _, name := range targets {
		if err := visit(name); err != nil {
			return nil, err
		}
	}
	return order, nil
}
