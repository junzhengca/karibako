//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/junzhengca/karibako/internal/vm"
)

const bashCompletion = `_karibako_complete() {
    local candidate
    local -a previous
    previous=("${COMP_WORDS[@]:1:COMP_CWORD-1}")
    COMPREPLY=()
    while IFS= read -r candidate; do
        COMPREPLY+=("$candidate")
    done < <(command "${COMP_WORDS[0]}" _complete "--prefix=${COMP_WORDS[COMP_CWORD]}" "${previous[@]}" 2>/dev/null)
}
complete -F _karibako_complete karibako
`

const powershellCompletion = `Register-ArgumentCompleter -Native -CommandName karibako, karibako.exe -ScriptBlock {
    param($wordToComplete, $commandAst, $cursorPosition)
    $arguments = @()
    $start = $cursorPosition - $wordToComplete.Length
    foreach ($element in ($commandAst.CommandElements | Select-Object -Skip 1)) {
        if ($element.Extent.EndOffset -gt $start) { break }
        if ($element -is [System.Management.Automation.Language.StringConstantExpressionAst]) {
            $arguments += $element.Value
        } elseif ($element -is [System.Management.Automation.Language.CommandParameterAst]) {
            $arguments += $element.Extent.Text
        } else { return }
    }
    $command = $commandAst.GetCommandName()
    if (!$command) { return }
    & $command _complete "--prefix=$wordToComplete" @arguments 2>$null | ForEach-Object {
        [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
    }
}
`

func completionScript(args []string, out io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: completion bash|powershell")
	}
	switch args[0] {
	case "bash":
		_, err := io.WriteString(out, bashCompletion)
		return err
	case "powershell":
		_, err := io.WriteString(out, powershellCompletion)
		return err
	default:
		return errors.New("usage: completion bash|powershell")
	}
}

func completeCLI(args []string, out io.Writer) error {
	if len(args) == 0 {
		return nil
	}
	prefix, found := strings.CutPrefix(args[0], "--prefix=")
	if !found {
		return nil
	}
	for _, candidate := range completionCandidates(prefix, args[1:]) {
		if _, err := fmt.Fprintln(out, candidate); err != nil {
			return err
		}
	}
	return nil
}

func completionCandidates(prefix string, words []string) []string {
	choices := map[string]bool{}
	add := func(text string) {
		if strings.HasPrefix(text, prefix) {
			choices[text] = true
		}
	}
	for len(words) > 0 {
		if strings.HasPrefix(words[0], "--lock-timeout=") {
			words = words[1:]
		} else if words[0] == "--lock-timeout" {
			words = words[1:]
			if len(words) > 0 && words[0] == "=" {
				words = words[1:]
			}
			// A duration is free text.
			if len(words) == 0 {
				return nil
			}
			words = words[1:]
		} else if value, joined := strings.CutPrefix(words[0], "--error-format="); joined {
			if value != "json" {
				return nil
			}
			words = words[1:]
		} else if words[0] == "--error-format" {
			words = words[1:]
			// Bash can pass the equals sign as its own word.
			if len(words) > 0 && words[0] == "=" {
				words = words[1:]
			}
			if len(words) == 0 {
				add("json")
				return slices.Sorted(maps.Keys(choices))
			}
			if words[0] != "json" {
				return nil
			}
			words = words[1:]
		} else {
			break
		}
	}
	if slices.Contains(words, "--") {
		return nil
	}
	if len(words) == 0 {
		if strings.HasPrefix(prefix, "--error-format=") {
			add("--error-format=json")
		}
		add("--help")
		add("--lock-timeout")
		add("--version")
	}
	namePosition := false
	for _, line := range strings.Split(usage, "\n") {
		line, ok := strings.CutPrefix(strings.TrimSpace(line), "karibako ")
		if !ok {
			continue
		}
		fields := strings.Fields(line)
		if strings.HasPrefix(fields[0], "[") {
			if len(words) == 0 && strings.HasPrefix(fields[0], "[--") {
				add(strings.Trim(fields[0], "[]"))
			}
			continue
		}
		if len(words) == 0 {
			add(fields[0])
			continue
		}
		if fields[0] != words[0] || len(fields) < 2 {
			continue
		}
		if fields[1][0] >= 'a' && fields[1][0] <= 'z' {
			if len(words) == 1 {
				for _, choice := range strings.Split(fields[1], "|") {
					add(choice)
				}
			}
			if len(words) < 2 || fields[1] != words[1] {
				continue
			}
		}
		if fields[1] == "NAME" && fields[0] != "create" {
			namePosition = true
		}
		// Leave values and guest arguments to the shell once a task is selected.
		if words[0] != "task" || len(words) == 1 || taskNamePosition(words[2:]) {
			if strings.HasPrefix(prefix, "-") {
				for _, field := range fields[1:] {
					field = strings.Trim(field, "[]|")
					if strings.HasPrefix(field, "--") && len(field) > 2 {
						add(field)
					}
				}
			}
		}
	}
	if len(words) > 0 && strings.HasPrefix(prefix, "-") {
		switch words[0] {
		case "plan", "create", "run", "matrix":
			for _, flag := range strings.Fields("--cpus --memory --disk --firmware --offline --bundle --label --exclude --include --allow-secret --submodule --path --lfs") {
				add(flag)
			}
		}
	}
	if len(words) == 1 && namePosition && !strings.HasPrefix(prefix, "-") {
		if home, err := vm.StoreHome(); err == nil {
			entries, _ := os.ReadDir(filepath.Join(home, "instances"))
			for _, entry := range entries {
				if entry.IsDir() && vm.ValidName(entry.Name()) {
					if _, err := (vm.Store{Home: home}).Read(entry.Name()); err == nil {
						add(entry.Name())
					}
				}
			}
		}
	}
	if len(words) >= 2 && words[0] == "task" && taskNamePosition(words[2:]) {
		if home, err := vm.StoreHome(); err == nil {
			if spec, err := (vm.Store{Home: home}).Read(words[1]); err == nil {
				for name := range spec.Tasks {
					add(name)
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(choices))
}

func taskNamePosition(args []string) bool {
	for len(args) > 0 {
		if args[0] == "--background" && len(args) == 1 {
			return true
		}
		flag, _, assigned := strings.Cut(args[0], "=")
		if flag == "--wait-port" || flag == "--wait-timeout" {
			if assigned {
				args = args[1:]
				continue
			}
			if len(args) < 2 {
				return false
			}
			args = args[2:]
			continue
		}
		return false
	}
	return true
}
