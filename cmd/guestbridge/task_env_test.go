package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/junzhengca/karibako/internal/task"
)

const taskEnvProbe = "KARIBAKO_TEST_TASK_ENV_PROBE"
const taskEnvValue = "KARIBAKO_TEST_TASK_ENV_VALUE"

func TestTaskEnvironmentIsLiteralAndLocalToChild(t *testing.T) {
	t.Setenv(taskEnvProbe, "yes")
	t.Setenv(taskEnvValue, "original")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	argv := []string{exe, "-test.run=^TestTaskEnvironmentProbe$"}
	encode := func(value any) string {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return base64.RawURLEncoding.EncodeToString(data)
	}
	paths := guestPaths{workspace: t.TempDir()}
	const literal = "雪 and spaces $HOME $(echo unwanted)"
	withEnv := append([]string{"exec-task", encode(task.Options{Env: map[string]string{taskEnvValue: literal}})}, argv...)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{withEnv, literal},
		{[]string{"exec", encode(argv)}, "original"},
	} {
		var out bytes.Buffer
		code, err := runHelper(tc.args, paths, nil, &out, io.Discard)
		if code != 0 || err != nil || out.String() != tc.want {
			t.Fatalf("task returned (%d, %v, %q), want %q", code, err, out.String(), tc.want)
		}
	}
	if got := os.Getenv(taskEnvValue); got != "original" {
		t.Fatalf("helper changed its own environment to %q", got)
	}
}

func TestTaskEnvironmentProbe(t *testing.T) {
	if os.Getenv(taskEnvProbe) == "yes" {
		fmt.Print(os.Getenv(taskEnvValue))
		os.Exit(0)
	}
}
