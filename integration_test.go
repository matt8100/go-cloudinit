package cloudinit

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCloudInitSchemaIntegration(t *testing.T) {
	checkSchema(t, Config{
		Hostname:          "schema-check",
		PackageUpdate:     Bool(true),
		Packages:          []PackageEntry{Package("curl")},
		WriteFiles:        []WriteFile{{Path: "/etc/test.txt", Content: "hello\n"}},
		SSHAuthorizedKeys: []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIexample schema@example"},
		Users: []UserEntry{
			UserReference("default"),
			{Name: "alice", Groups: []string{"sudo"}, LockPasswd: Bool(false)},
		},
		RunCmd: []Command{
			ShellCommand("echo schema"),
		},
		PowerState: &PowerState{
			Mode:  Reboot,
			Delay: DelayNow(),
		},
	})
}

func TestCloudInitSchemaExpandedModuleIntegration(t *testing.T) {
	checkSchema(t, expandedModulesConfig())
}

func TestCloudInitSchemaAwkwardValuesIntegration(t *testing.T) {
	checkSchema(t, Config{
		Users:      []UserEntry{},
		User:       &UserEntry{Name: "alice", ExpireDate: "2030-01-31"},
		RunCmd:     []Command{ExecCommand(append([]string{"test"}, awkwardStrings...)...)},
		WriteFiles: []WriteFile{{Path: "/x", Content: "\n[Unit]\nDescription=x\n"}},
		Mounts:     []MountEntry{{Spec: "ephemeral0", File: "/mnt"}},
		YumRepos:   YumRepos{"mongodb-org-7.0": {BaseURL: "https://yum.example.com/mongodb"}},
		NTP: &NTPConfig{"ntp_client": "mine", "config": map[string]any{
			"confpath": "/etc/mine.conf", "check_exe": "mined", "packages": []string{"mine"}, "service_name": "mine", "template": "x"}},
	})
}

// TestRenderedValuesReadBackByPyYAML uses the parser cloud-init uses.
func TestRenderedValuesReadBackByPyYAML(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil || exec.Command(python, "-c", "import yaml").Run() != nil {
		t.Skip("python3 with PyYAML not available")
	}

	items := []any{1e6, 2.5e6, 1e-5, 1e100, 0.5, 5.0, 7, true, nil}
	for _, s := range awkwardStrings {
		items = append(items, s)
	}
	want := map[string]any{"nested": []any{[]any{items}}, "<<": map[string]any{"=": "<<"}}
	rendered, err := Config{Extra: RawObject{"v": want}}.Render()
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	cmd := exec.Command(python, "-c", "import json, sys, yaml; print(json.dumps(yaml.safe_load(sys.stdin.buffer)['v']))")
	cmd.Stdin = bytes.NewReader(rendered)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("PyYAML failed: %v\n%s\n%s", err, output, rendered)
	}
	var got, wantJSON any
	if err := json.Unmarshal(output, &got); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &wantJSON); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, wantJSON) {
		t.Fatalf("PyYAML read\n%q\nwant\n%q\nfrom\n%s", got, wantJSON, rendered)
	}
}

func checkSchema(t *testing.T, cfg Config) {
	t.Helper()
	if _, err := exec.LookPath("cloud-init"); err != nil {
		t.Skip("cloud-init binary not available")
	}

	rendered, err := cfg.Render()
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "cloud-config.yaml")
	if err := os.WriteFile(path, rendered, 0o600); err != nil {
		t.Fatalf("os.WriteFile() error = %v", err)
	}

	cmd := exec.Command("cloud-init", "schema", "-c", path, "-t", "cloud-config")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("cloud-init schema failed: %v\n%s", err, output)
	}
}
