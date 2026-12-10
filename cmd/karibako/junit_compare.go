//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/junzhengca/karibako/internal/workspace"
)

type junitCaseIdentity struct {
	Commit string `json:"commit"`
	Task   string `json:"task"`
	Class  string `json:"class,omitempty"`
	Name   string `json:"name"`
}

type junitOutcomeEvidence struct {
	Outcome    string `json:"outcome"`
	Sandbox    string `json:"sandbox"`
	Generation string `json:"generation"`
	Artifact   string `json:"artifact"`
	Receipt    string `json:"receipt"`
}

type junitOutcomeGroup struct {
	junitCaseIdentity
	Runs     int                    `json:"runs"`
	Passed   int                    `json:"passed"`
	Skipped  int                    `json:"skipped"`
	Failed   int                    `json:"failed"`
	Evidence []junitOutcomeEvidence `json:"evidence"`
}

func compareJUnit(home string, args []string, out io.Writer) error {
	if len(args) == 0 || len(args)%4 != 0 {
		return errors.New("usage: compare-junit TASK NAME GENERATION PATH [TASK NAME GENERATION PATH ...]")
	}
	type source struct {
		ref      workspace.ExportRef
		artifact string
	}
	type observation struct {
		group int
		ref   workspace.ExportRef
	}
	groups := []junitOutcomeGroup{}
	groupIndex := map[junitCaseIdentity]int{}
	observed := map[observation]string{}
	commits := map[workspace.ExportRef]string{}
	reports := map[source]junitReport{}
	for i := 0; i < len(args); i += 4 {
		task, ref, artifact := args[i], workspace.ExportRef{Name: args[i+1], Generation: args[i+2]}, args[i+3]
		if strings.TrimSpace(task) == "" {
			return errors.New("a task name is required for each JUnit report")
		}
		s := source{ref, artifact}
		report, loaded := reports[s]
		if !loaded {
			var err error
			report, err = readJUnitReport(home, ref.Name, ref.Generation, artifact)
			if err != nil {
				return err
			}
			reports[s] = report
		}
		commit, checked := commits[ref]
		if !checked {
			var err error
			commit, err = workspace.ExportImportCommit(home, ref)
			if err != nil {
				return err
			}
			commits[ref] = commit
		}
		for _, testcase := range report.Cases {
			key := junitCaseIdentity{Commit: commit, Task: task, Class: testcase.Class, Name: testcase.Name}
			index, exists := groupIndex[key]
			if !exists {
				index = len(groups)
				groupIndex[key] = index
				groups = append(groups, junitOutcomeGroup{junitCaseIdentity: key})
			}
			sample := observation{index, ref}
			if previous, recorded := observed[sample]; recorded {
				if previous != testcase.Outcome {
					return fmt.Errorf("%s/%s has conflicting outcomes for task %q case %q / %q",
						ref.Name, ref.Generation, task, testcase.Class, testcase.Name)
				}
				continue
			}
			observed[sample] = testcase.Outcome
			group := &groups[index]
			group.Runs++
			switch testcase.Outcome {
			case "passed":
				group.Passed++
			case "skipped":
				group.Skipped++
			case "failed":
				group.Failed++
			}
			group.Evidence = append(group.Evidence, junitOutcomeEvidence{
				Outcome: testcase.Outcome, Sandbox: ref.Name, Generation: ref.Generation,
				Artifact: artifact, Receipt: report.Receipt,
			})
		}
	}
	return printJSON(out, struct {
		Cases []junitOutcomeGroup `json:"cases"`
	}{Cases: groups})
}
