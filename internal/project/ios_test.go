package project

import (
	"fmt"
	"strings"
	"testing"
)

func TestIOSSimulatorRequiresMatchingCheckoutGrant(t *testing.T) {
	repo, home := t.TempDir(), t.TempDir()
	request := `[[services]]
name = "ios"
kind = "ios-simulator"
port = 9580
runtime = "com.apple.CoreSimulator.SimRuntime.iOS-18-5"
device_type = "com.apple.CoreSimulator.SimDeviceType.iPhone-16"
`
	file(t, repo, "karibako.toml", request)
	if _, err := Load(repo, home); err == nil {
		t.Fatal("accepted simulator without a checkout grant")
	}
	grant := strings.Replace(request, "[[services]]", fmt.Sprintf("[[grants]]\nrepo = %q", repo), 1)
	file(t, home, "config.toml", strings.Replace(grant, "iPhone-16", "iPhone-15", 1))
	if _, err := Load(repo, home); err == nil {
		t.Fatal("accepted a different device type")
	}
	file(t, home, "config.toml", grant+"ssh_host = \"mac-worker\"\n")
	cfg, err := Load(repo, home)
	if err != nil || len(cfg.Services) != 1 || cfg.Services[0].Endpoint != "mac-worker" {
		t.Fatalf("approved simulator: %v, %v", cfg.Services, err)
	}
	file(t, repo, "karibako.toml", request+"ssh_host = \"other-host\"\n")
	if _, err := Load(repo, home); err == nil {
		t.Fatal("accepted a guest-chosen worker")
	}
	const template = "7CBB7395-E3FD-4CEC-93FE-A850758531E7"
	file(t, repo, "karibako.toml", request)
	file(t, home, "config.toml", grant+"ssh_host = \"mac-worker\"\nsimulator_template = \"not-an-id\"\n")
	if _, err := Load(repo, home); err == nil {
		t.Fatal("accepted an invalid template UUID")
	}
	file(t, home, "config.toml", grant+"ssh_host = \"mac-worker\"\nsimulator_template = \""+template+"\"\n")
	cfg, err = Load(repo, home)
	if err != nil || len(cfg.Services) != 1 || cfg.Services[0].Template != template {
		t.Fatalf("approved template: %v, %v", cfg.Services, err)
	}
	file(t, repo, "karibako.toml", request+"simulator_template = \""+template+"\"\n")
	if _, err := Load(repo, home); err == nil {
		t.Fatal("accepted a guest-chosen template")
	}
}
