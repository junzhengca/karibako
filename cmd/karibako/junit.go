//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/junzhengca/karibako/internal/workspace"
)

const maxJUnitBytes = 8 << 20

type junitCase struct {
	Class   string
	Name    string
	Outcome string
}

type junitReport struct {
	Name, Generation, Artifact, Receipt string
	Cases                               []junitCase
}

type junitFailure struct {
	Class    string `json:"class,omitempty"`
	Name     string `json:"name"`
	Artifact string `json:"artifact"`
	Receipt  string `json:"receipt"`
}

type junitRun struct {
	Name       string         `json:"name"`
	Generation string         `json:"generation"`
	Receipt    string         `json:"receipt"`
	Passed     int            `json:"passed"`
	Skipped    int            `json:"skipped"`
	Failed     int            `json:"failed"`
	Failures   []junitFailure `json:"failures,omitempty"`
}

func summarizeJUnit(home string, args []string, out io.Writer) error {
	reports, err := loadJUnitReports(home, args)
	if err != nil {
		return err
	}
	runs := []junitRun{}
	indices := map[[2]string]int{}
	for _, report := range reports {
		key := [2]string{report.Name, report.Generation}
		i, exists := indices[key]
		if !exists {
			i = len(runs)
			indices[key] = i
			runs = append(runs, junitRun{Name: report.Name, Generation: report.Generation, Receipt: report.Receipt})
		}
		run := &runs[i]
		for _, testcase := range report.Cases {
			switch testcase.Outcome {
			case "passed":
				run.Passed++
			case "skipped":
				run.Skipped++
			case "failed":
				run.Failed++
				run.Failures = append(run.Failures, junitFailure{
					Class: testcase.Class, Name: testcase.Name,
					Artifact: report.Artifact, Receipt: report.Receipt,
				})
			}
		}
	}
	return printJSON(out, struct {
		Runs []junitRun `json:"runs"`
	}{Runs: runs})
}

func loadJUnitReports(home string, args []string) ([]junitReport, error) {
	if len(args) == 0 || len(args)%3 != 0 {
		return nil, errors.New("usage: junit NAME GENERATION PATH [NAME GENERATION PATH ...]")
	}
	seen := map[[3]string]bool{}
	var reports []junitReport
	for i := 0; i < len(args); i += 3 {
		key := [3]string{args[i], args[i+1], args[i+2]}
		if seen[key] {
			continue
		}
		seen[key] = true
		report, err := readJUnitReport(home, key[0], key[1], key[2])
		if err != nil {
			return nil, err
		}
		reports = append(reports, report)
	}
	return reports, nil
}

func readJUnitReport(home, name, generation, artifact string) (junitReport, error) {
	data, receipt, err := workspace.ReadExportArtifact(home, name, generation, artifact, maxJUnitBytes)
	if err != nil {
		return junitReport{}, fmt.Errorf("JUnit artifact %s/%s/%s: %w", name, generation, artifact, err)
	}
	cases, err := parseJUnitCases(data)
	if err != nil {
		return junitReport{}, fmt.Errorf("JUnit artifact %s/%s/%s: %w", name, generation, artifact, err)
	}
	return junitReport{Name: name, Generation: generation, Artifact: artifact, Receipt: receipt, Cases: cases}, nil
}

func parseJUnitCases(data []byte) ([]junitCase, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	type element struct{ kind, name string }
	var stack []element
	var cases []junitCase
	var current junitCase
	caseDepth := 0
	rootSeen := false
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch token := token.(type) {
		case xml.Directive:
			return nil, errors.New("JUnit XML directives are unsupported")
		case xml.CharData:
			if len(stack) == 0 && strings.TrimSpace(string(token)) != "" {
				return nil, errors.New("unexpected text outside the JUnit report")
			}
		case xml.StartElement:
			kind := token.Name.Local
			depth := len(stack)
			switch {
			case depth == 0:
				if rootSeen || (kind != "testsuite" && kind != "testsuites") {
					return nil, errors.New("expected one JUnit testsuite or testsuites root")
				}
				rootSeen = true
			case depth >= 128:
				return nil, errors.New("JUnit XML nesting exceeds 128 levels")
			case caseDepth == 0 && kind == "testcase" && stack[depth-1].kind == "testsuite":
				current = junitCase{Class: junitAttr(token, "classname"), Name: junitAttr(token, "name"), Outcome: "passed"}
				if current.Name == "" {
					return nil, errors.New("JUnit testcase is missing its name")
				}
				if current.Class == "" {
					current.Class = stack[depth-1].name
				}
				caseDepth = depth + 1
			case caseDepth == depth:
				switch kind {
				case "failure", "error":
					current.Outcome = "failed"
				case "skipped":
					if current.Outcome == "passed" {
						current.Outcome = "skipped"
					}
				}
			}
			stack = append(stack, element{kind, junitAttr(token, "name")})
		case xml.EndElement:
			if len(stack) == caseDepth {
				cases = append(cases, current)
				caseDepth = 0
			}
			stack = stack[:len(stack)-1]
		}
	}
	if !rootSeen {
		return nil, errors.New("missing JUnit report root")
	}
	return cases, nil
}

func junitAttr(token xml.StartElement, name string) string {
	for _, attr := range token.Attr {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}
