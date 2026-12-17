package cloudinit

import (
	"os"
	"os/exec"
	"path/filepath"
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
