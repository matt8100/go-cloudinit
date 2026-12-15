package cloudinit

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestConfigRender(t *testing.T) {
	cfg := Config{
		Hostname:               "web-01",
		FQDN:                   "web-01.example.internal",
		PreserveHostname:       Bool(false),
		PreferFQDNOverHostname: Bool(true),
		CreateHostnameFile:     Bool(true),
		ManageEtcHosts:         ManageEtcHostsLocalhostValue(),
		Locale:                 Locale("en_US.UTF-8"),
		Timezone:               "UTC",
		PackageUpdate:          Bool(true),
		PackageUpgrade:         Bool(true),
		Packages: []PackageEntry{
			Package("curl"),
			VersionedPackage("jq", "1.6-2"),
			APTPackages(PackageSpec{Name: "git"}),
			SnapPackages(PackageSpec{Name: "microk8s"}),
		},
		BootCmd: []Command{
			ExecCommand("cloud-init-per", "always", "hello", "echo", "booting"),
		},
		RunCmd: []Command{
			ShellCommand("echo ready"),
			ExecCommand("systemctl", "restart", "sshd"),
			NullCommand(),
		},
		WriteFiles: []WriteFile{
			{
				Path:        "/etc/motd",
				Content:     "managed by go-cloudinit\n",
				Permissions: "0644",
			},
		},
		Groups: []GroupEntry{
			Group("developers", "alice"),
		},
		User: DefaultUserReference("default"),
		Users: []UserEntry{
			UserReference("default"),
			{
				Name:              "alice",
				Groups:            []string{"developers", "sudo"},
				SSHAuthorizedKeys: []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIexample alice@example"},
				Shell:             "/bin/bash",
				LockPasswd:        Bool(false),
			},
		},
		SSHPWAuth:          BoolValue(false),
		SSHAuthorizedKeys:  []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIroot root@example"},
		SSHImportID:        []string{"gh:alice"},
		SSHDeleteKeys:      Bool(true),
		SSHGenKeyTypes:     []SSHKeyType{SSHKeyRSA, SSHKeyED25519},
		DisableRoot:        Bool(true),
		AllowPublicSSHKeys: Bool(true),
		SSHQuietKeygen:     Bool(true),
		SSHPublishHostKeys: &SSHPublishHostKeys{
			Enabled:   Bool(true),
			Blacklist: []string{"rsa"},
		},
		CACerts: &CACertsConfig{
			Trusted: []string{"-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----"},
		},
		FinalMessage: "cloud-init finished",
		Mounts: []MountEntry{
			{Spec: "ephemeral0", File: "/mnt", VFSType: "auto", Options: "defaults,nofail", Freq: "0", PassNo: "2"},
		},
		MountDefaultFields: &MountDefaults{
			nil,
			nil,
			StringPtr("auto"),
			StringPtr("defaults,nofail,x-systemd.after=cloud-init-network.service"),
			StringPtr("0"),
			StringPtr("2"),
		},
		Swap: &SwapDefinition{
			Filename: "/swapfile",
			Size:     HumanSize("1G"),
			MaxSize:  BytesSize(2147483648),
		},
		PhoneHome: &PhoneHomeConfig{
			URL:   "https://example.internal/phone-home",
			Post:  PhoneHomeAllFields(),
			Tries: Int(3),
		},
		PowerState: &PowerState{
			Mode:      Reboot,
			Delay:     DelayNow(),
			Timeout:   Int(30),
			Condition: ConditionCommand(ExecCommand("test", "-f", "/var/run/reboot-required")),
		},
		GrowPart: &GrowPartConfig{
			Mode:    GrowPartAuto,
			Devices: []string{"/"},
		},
		ResizeRootFS: ResizeRootFSBackground(),
	}

	rendered, err := cfg.Render()
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	if !strings.HasPrefix(string(rendered), Header) {
		t.Fatalf("rendered config missing %q prefix: %s", Header, rendered)
	}

	body := strings.TrimPrefix(string(rendered), Header)
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("rendered YAML failed to parse: %v", err)
	}

	for _, needle := range []string{
		"hostname: web-01",
		"manage_etc_hosts: localhost",
		"package_update: true",
		"- - jq",
		"  - 1.6-2",
		"ssh_pwauth: false",
		"resize_rootfs: noblock",
		"url: https://example.internal/phone-home",
		"mode: reboot",
	} {
		if !strings.Contains(string(rendered), needle) {
			t.Fatalf("rendered config missing %q\n%s", needle, rendered)
		}
	}
}

func TestConfigRenderExtensionsAndExplicitEmptyDisableRootOpts(t *testing.T) {
	cfg := Config{
		DisableRootOpts: StringPtr(""),
		Extra: RawObject{
			"vendor_config": RawObject{"enabled": true},
		},
	}

	rendered, err := cfg.Render()
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	for _, needle := range []string{
		"disable_root_opts: \"\"",
		"vendor_config:\n    enabled: true",
	} {
		if !strings.Contains(string(rendered), needle) {
			t.Fatalf("rendered config missing %q\n%s", needle, rendered)
		}
	}
}

func TestConfigExtraRejectsSupportedModuleNames(t *testing.T) {
	err := (Config{Extra: RawObject{"hostname": "vendor-host"}}).Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for extension colliding with a supported module")
	}
	if !strings.Contains(err.Error(), "extra.hostname") {
		t.Fatalf("expected collision error path, got %v", err)
	}
}

func TestValidateReportsFieldPaths(t *testing.T) {
	cfg := Config{
		ManageEtcHosts: &ManageEtcHostsValue{Mode: "invalid"},
		WriteFiles: []WriteFile{
			{
				Encoding: "rot13",
			},
		},
		Users: []UserEntry{
			{
				Name:              "alice",
				SSHRedirectUser:   Bool(true),
				SSHAuthorizedKeys: []string{"ssh-ed25519 AAAA alice@example"},
			},
		},
		PhoneHome: &PhoneHomeConfig{
			URL: "not-a-url",
			Post: &PhoneHomePost{
				Fields: []PhoneHomeField{"bad_field"},
			},
		},
		PowerState: &PowerState{},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid config")
	}

	message := err.Error()
	for _, needle := range []string{
		"manage_etc_hosts",
		"write_files[0].path",
		"write_files[0].encoding",
		"users[0].ssh_authorized_keys",
		"phone_home.url",
		"phone_home.post[0]",
		"power_state.mode",
	} {
		if !strings.Contains(message, needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, message)
		}
	}
}

func TestMountEntryMarshalYAMLPreservesEmptyOptionalColumns(t *testing.T) {
	value, err := MountEntry{
		Spec:    "ephemeral0",
		File:    "/mnt",
		Options: "defaults,nofail",
	}.MarshalYAML()
	if err != nil {
		t.Fatalf("MarshalYAML() error = %v", err)
	}

	values, ok := value.([]string)
	if !ok {
		t.Fatalf("MarshalYAML() returned %T, want []string", value)
	}

	want := []string{"ephemeral0", "/mnt", "", "defaults,nofail"}
	if len(values) != len(want) {
		t.Fatalf("MarshalYAML() returned %v, want %v", values, want)
	}
	for i := range want {
		if values[i] != want[i] {
			t.Fatalf("MarshalYAML() returned %v, want %v", values, want)
		}
	}
}

func TestUnionWrapperMarshalYAMLRejectsZeroValues(t *testing.T) {
	if _, err := (StringOrStringSlice{}).MarshalYAML(); err == nil {
		t.Fatal("StringOrStringSlice.MarshalYAML() returned nil error for zero value")
	}
	if _, err := (StringOrInt{}).MarshalYAML(); err == nil {
		t.Fatal("StringOrInt.MarshalYAML() returned nil error for zero value")
	}
	if _, err := (BoolOrStringDeprecated{}).MarshalYAML(); err == nil {
		t.Fatal("BoolOrStringDeprecated.MarshalYAML() returned nil error for zero value")
	}
}

func TestValidateAcceptsFileURIs(t *testing.T) {
	cfg := Config{
		WriteFiles: []WriteFile{
			{
				Path: "/etc/example.txt",
				Source: &WriteFileSource{
					URI: "file:///var/lib/cloud/source.txt",
				},
			},
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateRejectsEmptyAPTConfig(t *testing.T) {
	cfg := Config{
		APT: &APTConfig{},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for empty apt config")
	}
	if !strings.Contains(err.Error(), "apt") {
		t.Fatalf("expected validation error to mention apt\n%s", err)
	}
}

func TestValidateRejectsSnapCollectionsWithBothForms(t *testing.T) {
	cfg := Config{
		Snap: &SnapConfig{
			Assertions: &StringCollection{
				List: []string{"assertion"},
				Map:  map[string]string{"a": "assertion"},
			},
			Commands: &CommandCollection{
				List: []Command{ShellCommand("install hello-world")},
				Map:  CommandMap{"cmd": ShellCommand("remove hello-world")},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for snap collections with both forms")
	}
	for _, needle := range []string{"snap.assertions", "snap.commands"} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsDuplicateSnapAssertions(t *testing.T) {
	cfg := Config{
		Snap: &SnapConfig{
			Assertions: &StringCollection{
				List: []string{"assertion", "assertion"},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for duplicate snap assertions")
	}
	if !strings.Contains(err.Error(), "snap.assertions[1]") {
		t.Fatalf("expected validation error to mention snap.assertions[1]\n%s", err)
	}
}

func TestValidateRejectsInvalidAPTMirrorConfig(t *testing.T) {
	cfg := Config{
		APT: &APTConfig{
			Primary: []APTMirrorConfig{
				{"uri": 1},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid apt mirror config")
	}
	for _, needle := range []string{
		"apt.primary[0].arches",
		"apt.primary[0].uri",
	} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsDuplicateAPTDisableSuites(t *testing.T) {
	cfg := Config{
		APT: &APTConfig{
			DisableSuites: []string{"updates", "updates"},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for duplicate apt.disable_suites entries")
	}
	if !strings.Contains(err.Error(), "apt.disable_suites[1]") {
		t.Fatalf("expected validation error to mention apt.disable_suites[1]\n%s", err)
	}
}

func TestValidateRejectsInvalidAPTMapKeys(t *testing.T) {
	cfg := Config{
		APT: &APTConfig{
			DebconfSelections: map[string]string{
				"": "debconf data",
			},
			Sources: map[string]APTSource{
				"": {Source: "deb https://apt.example.com stable main"},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid apt map keys")
	}
	for _, needle := range []string{"apt.debconf_selections", "apt.sources"} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateAcceptsPathBasedAbsoluteURI(t *testing.T) {
	cfg := Config{
		APT: &APTConfig{
			Primary: []APTMirrorConfig{
				{
					"arches": []string{"default"},
					"uri":    "mirror+file:///etc/apt/mirrors/ubuntu.list",
				},
			},
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateRejectsInlineMapKeyConflicts(t *testing.T) {
	cfg := Config{
		YumRepos: YumRepos{
			"epel": {
				BaseURL: "https://yum.example.com/epel",
				Options: map[string]any{"enabled": "yes"},
			},
		},
		Zypper: &ZypperConfig{
			Repos: []ZypperRepo{
				{
					ID:      "base",
					BaseURL: "https://zypper.example.com/base",
					Options: map[string]any{"id": "shadow"},
				},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for inline map key conflicts")
	}
	for _, needle := range []string{
		"yum_repos.epel.enabled",
		"zypper.repos[0].id",
	} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsNonScalarYumRepoOption(t *testing.T) {
	cfg := Config{
		YumRepos: YumRepos{
			"epel": {
				BaseURL: "https://yum.example.com/epel",
				Options: map[string]any{"gpgcheck": []int{1}},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for non-scalar yum repo option")
	}
	if !strings.Contains(err.Error(), "yum_repos.epel.gpgcheck") {
		t.Fatalf("expected validation error to mention yum_repos.epel.gpgcheck\n%s", err)
	}
}

func TestValidateRejectsInvalidYumRepoNames(t *testing.T) {
	cfg := Config{
		YumRepos: YumRepos{
			"": {
				BaseURL: "https://yum.example.com/empty",
			},
			"epel": {
				BaseURL: "https://yum.example.com/epel",
				Options: map[string]any{"bad-opt": true},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid yum repo names")
	}
	for _, needle := range []string{"yum_repos", "yum_repos.epel.bad-opt"} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestRenderReturnsErrorInsteadOfPanickingOnInlineMapConflicts(t *testing.T) {
	cfg := Config{
		YumRepos: YumRepos{
			"epel": {
				BaseURL: "https://yum.example.com/epel",
				Options: map[string]any{"enabled": "yes"},
			},
		},
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("Render() panicked: %v", recovered)
		}
	}()

	if _, err := cfg.Render(); err == nil {
		t.Fatal("Render() returned nil error for inline map key conflict")
	}
}

func TestValidateRejectsEmptyAPKRepos(t *testing.T) {
	cfg := Config{
		APKRepos: &APKReposConfig{},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for empty apk_repos")
	}
	if !strings.Contains(err.Error(), "apk_repos") {
		t.Fatalf("expected validation error to mention apk_repos\n%s", err)
	}
}

func TestValidateRejectsReferenceUserWithAdditionalFields(t *testing.T) {
	cfg := Config{
		Users: []UserEntry{
			{
				Reference: "default",
				Groups:    []string{"sudo"},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid reference user")
	}
	if !strings.Contains(err.Error(), "users[0]") {
		t.Fatalf("expected validation error to mention users[0]\n%s", err)
	}
}

func TestValidateRejectsSSHSettingsWithoutHomeDirectory(t *testing.T) {
	cfg := Config{
		Users: []UserEntry{
			{
				Name:              "alice",
				NoCreateHome:      Bool(true),
				SSHAuthorizedKeys: []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIexample alice@example"},
			},
			{
				Name:        "daemon",
				System:      Bool(true),
				SSHImportID: []string{"gh:alice"},
			},
			{
				Name:            "redirect",
				NoCreateHome:    Bool(true),
				SSHRedirectUser: Bool(true),
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for SSH settings without a home directory")
	}
	for _, needle := range []string{
		"users[0].ssh_authorized_keys",
		"users[1].ssh_import_id",
		"users[2].ssh_redirect_user",
	} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsUserWithNameAndSnapUser(t *testing.T) {
	cfg := Config{
		Users: []UserEntry{
			{
				Name:     "alice",
				SnapUser: "alice-snap",
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for conflicting user identity fields")
	}
	if !strings.Contains(err.Error(), "users[0]") {
		t.Fatalf("expected validation error to mention users[0]\n%s", err)
	}
}

func TestUserEntryMarshalYAMLRejectsConflictingIdentityFields(t *testing.T) {
	_, err := UserEntry{Name: "alice", SnapUser: "alice-snap"}.MarshalYAML()
	if err == nil {
		t.Fatal("MarshalYAML() returned nil error for conflicting user identity fields")
	}
}

func TestUserEntryMarshalYAMLRejectsReferenceWithAdditionalFields(t *testing.T) {
	_, err := UserEntry{Reference: "default", Groups: []string{"sudo"}}.MarshalYAML()
	if err == nil {
		t.Fatal("MarshalYAML() returned nil error for reference user with additional fields")
	}
}

func TestValidateRequiresManageResolvConfTrue(t *testing.T) {
	cfg := Config{
		ManageResolvConf: Bool(false),
		ResolvConf: &ResolvConfConfig{
			Nameservers: []string{"1.1.1.1"},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error when manage_resolv_conf is false")
	}
	if !strings.Contains(err.Error(), "manage_resolv_conf") {
		t.Fatalf("expected validation error to mention manage_resolv_conf\n%s", err)
	}
}

func TestValidateRejectsDuplicateSSHConsoleBlacklists(t *testing.T) {
	cfg := Config{
		SSHKeyConsoleBlacklist: []string{"rsa", "rsa"},
		SSHFPConsoleBlacklist:  []string{"sha256", "sha256"},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for duplicate SSH console blacklist entries")
	}
	for _, needle := range []string{
		"ssh_key_console_blacklist[1]",
		"ssh_fp_console_blacklist[1]",
	} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsRandomSeedCommandRequiredWithoutCommand(t *testing.T) {
	cfg := Config{
		RandomSeed: &RandomSeedConfig{
			CommandRequired: Bool(true),
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error when random_seed.command_required is true without command")
	}
	if !strings.Contains(err.Error(), "random_seed.command") {
		t.Fatalf("expected validation error to mention random_seed.command\n%s", err)
	}
}

func TestValidateRejectsRandomSeedCommandWithEmptyExecutable(t *testing.T) {
	cfg := Config{
		RandomSeed: &RandomSeedConfig{
			Command: []string{""},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for empty random_seed.command entry")
	}
	if !strings.Contains(err.Error(), "random_seed.command[0]") {
		t.Fatalf("expected validation error to mention random_seed.command[0]\n%s", err)
	}
}

func TestValidateAllowsSwapWithoutFilename(t *testing.T) {
	cfg := Config{
		Swap: &SwapDefinition{
			Size: AutoSize(),
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateRejectsInvalidFSSetupPartitionString(t *testing.T) {
	cfg := Config{
		FSSetup: []FilesystemSetup{
			{
				Filesystem: "ext4",
				Device:     "/dev/sda1",
				Partition:  &StringOrInt{String: "foo"},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid fs_setup partition")
	}
	if !strings.Contains(err.Error(), "fs_setup[0].partition") {
		t.Fatalf("expected validation error to mention fs_setup[0].partition\n%s", err)
	}
}

func TestValidateAllowsCmdOnlyFSSetup(t *testing.T) {
	cfg := Config{
		FSSetup: []FilesystemSetup{
			{
				Device: "/dev/sda1",
				Cmd: &StringOrStringSlice{
					String: "mkfs.custom %(device)s",
				},
			},
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateRejectsInvalidDiskLayoutInvariants(t *testing.T) {
	cfg := Config{
		DiskSetup: DiskSetupMap{
			"empty": {
				Layout: &DiskLayout{},
			},
			"mixed": {
				Layout: &DiskLayout{
					Enabled: Bool(true),
					Parts:   []PartitionLayout{{Size: 50}},
				},
			},
			"badparts": {
				Layout: &DiskLayout{
					Parts: []PartitionLayout{{Size: 0}},
				},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid disk layouts")
	}
	for _, needle := range []string{
		"disk_setup.empty.layout",
		"disk_setup.mixed.layout",
		"disk_setup.badparts.layout.parts[0].size",
	} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsEmptyDeviceAliasAndDiskSetupKeys(t *testing.T) {
	cfg := Config{
		DeviceAliases: map[string]string{
			"": "/dev/sda",
		},
		DiskSetup: DiskSetupMap{
			"": {
				Layout: &DiskLayout{
					Parts: []PartitionLayout{{Size: 50}},
				},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for empty device_aliases or disk_setup keys")
	}
	for _, needle := range []string{"device_aliases", "disk_setup"} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsEmptyUnionWrappers(t *testing.T) {
	cfg := Config{
		FSSetup: []FilesystemSetup{
			{
				Filesystem: "ext4",
				Device:     "/dev/sda1",
				Partition:  &StringOrInt{},
				ExtraOpts:  &StringOrStringSlice{},
			},
		},
		GrubDpkg: &GrubDpkgConfig{
			GrubPCInstallDevicesEmpty: &BoolOrStringDeprecated{},
		},
		Rsyslog: &RsyslogConfig{
			ServiceReloadCommand: &StringOrStringSlice{},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for empty union wrappers")
	}
	for _, needle := range []string{
		"fs_setup[0].partition",
		"fs_setup[0].extra_opts",
		"grub_dpkg.grub-pc/install_devices_empty",
		"rsyslog.service_reload_command",
	} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsAnsibleMissingRuntimeRequiredKeys(t *testing.T) {
	cfg := Config{
		Ansible: &AnsibleConfig{},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for ansible config missing runtime-required keys")
	}
	for _, needle := range []string{"ansible.install_method", "ansible.package_name"} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsIncompleteAnsibleSetupControllerRun(t *testing.T) {
	cfg := Config{
		Ansible: &AnsibleConfig{
			InstallMethod: AnsibleInstallMethodPip,
			PackageName:   "ansible",
			SetupController: &AnsibleSetupController{
				RunAnsible: []AnsibleRun{{ModuleName: "ping"}},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for incomplete ansible setup_controller run")
	}
	for _, needle := range []string{
		"ansible.setup_controller.run_ansible[0].playbook_dir",
		"ansible.setup_controller.run_ansible[0].playbook_name",
	} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsNegativeAnsibleRunNumericOptions(t *testing.T) {
	cfg := Config{
		Ansible: &AnsibleConfig{
			InstallMethod: AnsibleInstallMethodDistro,
			PackageName:   "ansible",
			SetupController: &AnsibleSetupController{
				RunAnsible: []AnsibleRun{
					{
						PlaybookDir:  "/srv/ansible",
						PlaybookName: "site.yml",
						Timeout:      Int(-1),
						Background:   Int(-1),
						Poll:         Int(-1),
						Forks:        Int(-1),
					},
				},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for negative ansible numeric options")
	}
	for _, needle := range []string{
		"ansible.setup_controller.run_ansible[0].timeout",
		"ansible.setup_controller.run_ansible[0].background",
		"ansible.setup_controller.run_ansible[0].poll",
		"ansible.setup_controller.run_ansible[0].forks",
	} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsDuplicateWireGuardReadinessProbeEntries(t *testing.T) {
	cfg := Config{
		WireGuard: &WireGuardConfig{
			Interfaces: []WireGuardInterface{
				{
					Name:       "wg0",
					ConfigPath: "/etc/wireguard/wg0.conf",
					Content:    "[Interface]\nPrivateKey = abc\n",
				},
			},
			ReadinessProbe: []string{"ping -c1 192.0.2.1", "ping -c1 192.0.2.1"},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for duplicate wireguard readinessprobe entries")
	}
	if !strings.Contains(err.Error(), "wireguard.readinessprobe[1]") {
		t.Fatalf("expected validation error to mention wireguard.readinessprobe[1]\n%s", err)
	}
}

func TestValidateRejectsWireGuardInterfaceMissingRequiredKeys(t *testing.T) {
	cfg := Config{
		WireGuard: &WireGuardConfig{
			Interfaces: []WireGuardInterface{
				{Name: "wg0", Content: "[Interface]\nPrivateKey = abc\n"},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for incomplete wireguard interface")
	}
	if !strings.Contains(err.Error(), "wireguard.interfaces[0].config_path") {
		t.Fatalf("expected validation error to mention wireguard.interfaces[0].config_path\n%s", err)
	}
}

func TestValidateRejectsInvalidRsyslogRemote(t *testing.T) {
	cfg := Config{
		Rsyslog: &RsyslogConfig{
			Remotes: map[string]string{"bad": "@@"},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid rsyslog remote")
	}
	if !strings.Contains(err.Error(), "rsyslog.remotes.bad") {
		t.Fatalf("expected validation error to mention rsyslog.remotes.bad\n%s", err)
	}
}

func TestValidateRejectsEmptyRsyslogRemote(t *testing.T) {
	cfg := Config{
		Rsyslog: &RsyslogConfig{
			Remotes: map[string]string{"main": ""},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for empty rsyslog remote")
	}
	if !strings.Contains(err.Error(), "rsyslog.remotes.main") {
		t.Fatalf("expected validation error to mention rsyslog.remotes.main\n%s", err)
	}
}

func TestValidateRejectsDuplicateRsyslogPackages(t *testing.T) {
	cfg := Config{
		Rsyslog: &RsyslogConfig{
			Packages: []string{"rsyslog", "rsyslog"},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for duplicate rsyslog.packages entries")
	}
	if !strings.Contains(err.Error(), "rsyslog.packages[1]") {
		t.Fatalf("expected validation error to mention rsyslog.packages[1]\n%s", err)
	}
}

func TestValidateAcceptsSpacewalkWithoutServer(t *testing.T) {
	cfg := Config{
		Spacewalk: &SpacewalkConfig{
			ActivationKey: "activation-key",
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateRejectsInvalidLandscapeTags(t *testing.T) {
	cfg := Config{
		Landscape: &LandscapeConfig{
			Client: &LandscapeClient{
				AccountName:   "account",
				ComputerTitle: "instance-1",
				Tags:          "bad tag",
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid landscape tags")
	}
	if !strings.Contains(err.Error(), "landscape.client.tags") {
		t.Fatalf("expected validation error to mention landscape.client.tags\n%s", err)
	}
}

func TestValidateRejectsDuplicateChefDirectories(t *testing.T) {
	cfg := Config{
		Chef: &ChefConfig{
			ServerURL:      "https://chef.example.com",
			ValidationName: "chef-validator",
			Directories:    []string{"/etc/chef", "/etc/chef"},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for duplicate chef.directories entries")
	}
	if !strings.Contains(err.Error(), "chef.directories[1]") {
		t.Fatalf("expected validation error to mention chef.directories[1]\n%s", err)
	}
}

func TestValidateAcceptsRepoOnlyRHSubscription(t *testing.T) {
	cfg := Config{
		RHSubscription: &RHSubscriptionConfig{
			EnableRepo: []string{"rhel-9-baseos-rpms"},
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateRejectsLXDMTUBelowMinusOne(t *testing.T) {
	cfg := Config{
		LXD: &LXDConfig{
			Bridge: &LXDBridge{
				Mode: LXDBridgeModeNew,
				MTU:  Int(-2),
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid lxd bridge mtu")
	}
	if !strings.Contains(err.Error(), "lxd.bridge.mtu") {
		t.Fatalf("expected validation error to mention lxd.bridge.mtu\n%s", err)
	}
}

func TestValidateRejectsNonScalarMCollectiveConfExtra(t *testing.T) {
	cfg := Config{
		MCollective: &MCollectiveConfig{
			Conf: &MCollectiveConf{
				PublicCert: "cert",
				Extra:      RawObject{"foo": []string{"bar"}},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for non-scalar mcollective.conf extra")
	}
	if !strings.Contains(err.Error(), "mcollective.conf.foo") {
		t.Fatalf("expected validation error to mention mcollective.conf.foo\n%s", err)
	}
}

func TestValidateRejectsNonHTTPUbuntuProProxy(t *testing.T) {
	cfg := Config{
		UbuntuPro: &UbuntuProConfig{
			Config: &UbuntuProSettings{
				HTTPProxy: StringSetting("ftp://proxy.example:21"),
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid ubuntu pro proxy scheme")
	}
	if !strings.Contains(err.Error(), "ubuntu_pro.config.http_proxy") {
		t.Fatalf("expected validation error to mention ubuntu_pro.config.http_proxy\n%s", err)
	}
}

func TestValidateRejectsIncompleteChefConfig(t *testing.T) {
	cfg := Config{
		Chef: &ChefConfig{
			InstallType: ChefInstallTypeOmnibus,
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for incomplete chef config")
	}
	for _, needle := range []string{"chef.server_url", "chef.validation_name"} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestSupportedModulesIncludesSwap(t *testing.T) {
	if _, ok := SupportedModuleSet()["swap"]; !ok {
		t.Fatal("SupportedModuleSet() missing swap")
	}
}

func TestValidateRejectsInvalidHotplugWhenValue(t *testing.T) {
	cfg := Config{
		Updates: &HotplugUpdates{
			Network: &HotplugNetworkConfig{When: []string{"bogus"}},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid updates.network.when value")
	}
	if !strings.Contains(err.Error(), "updates.network.when[0]") {
		t.Fatalf("expected validation error to mention updates.network.when[0]\n%s", err)
	}
}

func TestValidateRejectsInvalidNTPConfig(t *testing.T) {
	cfg := Config{
		NTP: &NTPConfig{
			"enabled": "no",
			"servers": []any{1},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid ntp config")
	}
	for _, needle := range []string{
		"ntp.enabled",
		"ntp.servers[0]",
	} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateAcceptsNamedMapTypesForNTPConfig(t *testing.T) {
	cfg := Config{
		NTP: &NTPConfig{
			"config": map[string]string{
				"check_exe": "ntpd",
			},
		},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestValidateRejectsUnsupportedNTPClient(t *testing.T) {
	cfg := Config{
		NTP: &NTPConfig{
			"ntp_client": "bogus",
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for unsupported ntp_client")
	}
	if !strings.Contains(err.Error(), "ntp.ntp_client") {
		t.Fatalf("expected validation error to mention ntp.ntp_client\n%s", err)
	}
}

func TestValidateRejectsInvalidNTPHostname(t *testing.T) {
	cfg := Config{
		NTP: &NTPConfig{
			"servers": []string{"http://bad"},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid ntp hostname")
	}
	if !strings.Contains(err.Error(), "ntp.servers[0]") {
		t.Fatalf("expected validation error to mention ntp.servers[0]\n%s", err)
	}
}

func TestValidateRejectsDuplicateNTPStringArrays(t *testing.T) {
	cfg := Config{
		NTP: &NTPConfig{
			"servers": []string{"ntp.example.com", "ntp.example.com"},
			"pools":   []string{"pool.example.com", "pool.example.com"},
			"peers":   []string{"peer.example.com", "peer.example.com"},
			"allow":   []string{"192.0.2.0/24", "192.0.2.0/24"},
			"config": map[string]any{
				"packages": []string{"chrony", "chrony"},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for duplicate NTP string-array entries")
	}
	for _, needle := range []string{
		"ntp.servers[1]",
		"ntp.pools[1]",
		"ntp.peers[1]",
		"ntp.allow[1]",
		"ntp.config.packages[1]",
	} {
		if !strings.Contains(err.Error(), needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, err)
		}
	}
}

func TestValidateRejectsConflictingUbuntuProNullableString(t *testing.T) {
	proxy := "https://proxy.example"
	cfg := Config{
		UbuntuPro: &UbuntuProConfig{
			Config: &UbuntuProSettings{
				HTTPProxy: &NullableString{String: &proxy, Null: true},
			},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for conflicting ubuntu pro nullable string")
	}
	if !strings.Contains(err.Error(), "ubuntu_pro.config.http_proxy") {
		t.Fatalf("expected validation error to mention ubuntu_pro.config.http_proxy\n%s", err)
	}
}

func TestValidateRejectsConflictingNullCommand(t *testing.T) {
	cfg := Config{
		RunCmd: []Command{
			{Null: true, String: "echo hi"},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for conflicting null command")
	}
	if !strings.Contains(err.Error(), "runcmd[0]") {
		t.Fatalf("expected validation error to mention runcmd[0]\n%s", err)
	}
}

func TestUnionRenderers(t *testing.T) {
	cfg := Config{
		Locale:       LocaleEnabled(false),
		SSHPWAuth:    StringValue("yes"),
		ResizeRootFS: ResizeRootFSEnabled(true),
		RunCmd: []Command{
			NullCommand(),
			ExecCommand("echo", "hi"),
		},
	}

	rendered, err := cfg.Render()
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	for _, needle := range []string{
		"locale: false",
		"ssh_pwauth: \"yes\"",
		"resize_rootfs: true",
		"- null",
		"- - echo",
		"  - hi",
	} {
		if !strings.Contains(string(rendered), needle) {
			t.Fatalf("rendered config missing %q\n%s", needle, rendered)
		}
	}
}

func TestAdditionalModulesRenderAndValidate(t *testing.T) {
	cfg := Config{
		APT: &APTConfig{
			PreserveSourcesList: Bool(true),
			Sources: map[string]APTSource{
				"corp": {
					Source:   "deb https://apt.example.com stable main",
					Filename: "corp.list",
				},
			},
		},
		APKRepos: &APKReposConfig{
			AlpineRepo: &AlpineRepo{
				Version: "v3.20",
			},
		},
		APTPipelining: IntStringValue("os"),
		Snap: &SnapConfig{
			Commands: &CommandCollection{
				List: []Command{ShellCommand("install hello-world")},
			},
		},
		YumRepoDir: "/etc/yum.repos.d",
		YumRepos: YumRepos{
			"epel": {
				BaseURL: "https://yum.example.com/epel",
				Name:    "EPEL",
			},
		},
		Zypper: &ZypperConfig{
			Repos: []ZypperRepo{
				{ID: "base", BaseURL: "https://zypper.example.com/base"},
			},
		},
		ByobuByDefault:     "enable-system",
		DisableEC2Metadata: Bool(true),
		Fan: &FanConfig{
			Config: "underlay eth0\n",
		},
		GrubDpkg: &GrubDpkgConfig{
			Enabled: Bool(true),
		},
		Updates: &HotplugUpdates{
			Network: &HotplugNetworkConfig{When: []string{"boot", "hotplug"}},
		},
		Keyboard: &KeyboardConfig{
			Layout: "us",
		},
		ManageResolvConf: Bool(true),
		ResolvConf: &ResolvConfConfig{
			Nameservers:   []string{"1.1.1.1"},
			SearchDomains: []string{"example.com"},
		},
		RandomSeed: &RandomSeedConfig{
			Data:     "seed-data",
			Encoding: "raw",
		},
		Drivers: &UbuntuDriversConfig{
			Nvidia: &NVIDIADrivers{
				LicenseAccepted: Bool(true),
				Version:         "550",
			},
		},
		Autoinstall: &UbuntuAutoinstallConfig{
			Version: 1,
		},
		NTP: &NTPConfig{
			"enabled": true,
			"servers": []string{"0.pool.ntp.org"},
		},
		Ansible: &AnsibleConfig{
			InstallMethod: AnsibleInstallMethodPip,
			PackageName:   "ansible",
			Pull: &AnsiblePull{
				URL:          "https://git.example.com/ops.git",
				PlaybookName: "site.yml",
			},
		},
		Chef: &ChefConfig{
			ServerURL:      "https://chef.example.com",
			ValidationName: "chef-validator",
		},
		Landscape: &LandscapeConfig{
			Client: &LandscapeClient{
				AccountName:   "acme",
				ComputerTitle: "node-01",
			},
		},
		LXD: &LXDConfig{
			Preseed: "config: {}\n",
		},
		MCollective: &MCollectiveConfig{
			Conf: &MCollectiveConf{
				PublicCert: "cert",
			},
		},
		Puppet: &PuppetConfig{
			Install: Bool(true),
		},
		RHSubscription: &RHSubscriptionConfig{
			Username: "user",
			Password: "pass",
		},
		Rsyslog: &RsyslogConfig{
			Configs: []RsyslogConfigEntry{RsyslogContent("*.* @192.0.2.15")},
		},
		SaltMinion: &SaltMinionConfig{
			Conf: RawObject{
				"master": "salt.example.com",
			},
		},
		Spacewalk: &SpacewalkConfig{
			Server:        "spacewalk.example.com",
			ActivationKey: "activation-key",
		},
		UbuntuPro: &UbuntuProConfig{
			Token: "pro-token",
		},
		WireGuard: &WireGuardConfig{
			Interfaces: []WireGuardInterface{
				{Name: "wg0", ConfigPath: "/etc/wireguard/wg0.conf", Content: "[Interface]\nPrivateKey = abc\n"},
			},
		},
	}

	rendered, err := cfg.Render()
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}

	for _, needle := range []string{
		"apt:",
		"apk_repos:",
		"apt_pipelining: os",
		"snap:",
		"yum_repos:",
		"zypper:",
		"disable_ec2_metadata: true",
		"manage_resolv_conf: true",
		"random_seed:",
		"ansible:",
		"landscape:",
		"wireguard:",
	} {
		if !strings.Contains(string(rendered), needle) {
			t.Fatalf("rendered config missing %q\n%s", needle, rendered)
		}
	}
}

func TestAdditionalModuleValidationErrors(t *testing.T) {
	cfg := Config{
		APKRepos: &APKReposConfig{
			AlpineRepo: &AlpineRepo{},
		},
		APTPipelining: IntStringValue("invalid"),
		YumRepos: YumRepos{
			"bad": {},
		},
		Zypper: &ZypperConfig{
			Repos: []ZypperRepo{{}},
		},
		ManageResolvConf: nil,
		ResolvConf:       &ResolvConfConfig{},
		Drivers: &UbuntuDriversConfig{
			Nvidia: &NVIDIADrivers{},
		},
		Autoinstall: &UbuntuAutoinstallConfig{},
		Ansible: &AnsibleConfig{
			Pull: &AnsiblePull{
				URL: "https://git.example.com/ops.git",
			},
		},
		Landscape: &LandscapeConfig{},
		WireGuard: &WireGuardConfig{
			Interfaces: []WireGuardInterface{{}},
		},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() returned nil error for invalid additional-module config")
	}

	message := err.Error()
	for _, needle := range []string{
		"apk_repos.alpine_repo.version",
		"apt_pipelining",
		"yum_repos.bad",
		"zypper.repos[0].id",
		"manage_resolv_conf",
		"drivers.nvidia.license-accepted",
		"autoinstall.version",
		"ansible.install_method",
		"ansible.package_name",
		"ansible.pull.playbook_name",
		"landscape.client",
		"wireguard.interfaces[0].name",
		"wireguard.interfaces[0].config_path",
		"wireguard.interfaces[0].content",
	} {
		if !strings.Contains(message, needle) {
			t.Fatalf("expected validation error to mention %q\n%s", needle, message)
		}
	}
}

func TestMarshalYAMLForms(t *testing.T) {
	tests := []struct {
		name  string
		value yaml.Marshaler
		want  string
	}{
		{"bool or string unset", BoolOrStringValue{}, "null"},
		{"int", IntValue(5), "5"},
		{"int bool", IntBoolValue(false), "false"},
		{"int string", IntStringValue("os"), "os"},
		{"int bool string unset", IntBoolStringValue{}, "null"},
		{"string slice as string", StringOrStringSlice{String: "auto"}, "auto"},
		{"string slice as list", StringOrStringSlice{List: []string{"a", "b"}}, "- a\n- b"},
		{"string or int as string", StringOrInt{String: "auto"}, "auto"},
		{"string or int as int", StringOrInt{Int: Int(1)}, "1"},
		{"nullable string", StringSetting("x"), "x"},
		{"nullable null", NullSetting(), "null"},
		{"nullable unset", NullableString{}, "null"},
		{"command map", CommandCollection{Map: CommandMap{"a": ShellCommand("x")}}, "a: x"},
		{"command collection unset", CommandCollection{}, "null"},
		{"string list", StringCollection{List: []string{"a"}}, "- a"},
		{"string map", StringCollection{Map: map[string]string{"a": "x"}}, "a: x"},
		{"string collection unset", StringCollection{}, "null"},
		{"hosts enabled", ManageEtcHostsEnabled(), "true"},
		{"hosts disabled", ManageEtcHostsDisabled(), "false"},
		{"locale unset", LocaleValue{}, "null"},
		{"resize unset", ResizeRootFSValue{}, "null"},
		{"versioned package", PackageSpec{Name: "jq", Version: "1.6"}, "- jq\n- \"1.6\""},
		{"group without members", Group("admins"), "admins"},
		{"auto size", AutoSize(), "auto"},
		{"size unset", SizeOrValue{}, "null"},
		{"remove layout", RemoveLayout(), "remove"},
		{"simple layout", SimpleLayout(true), "true"},
		{"partition layout", DiskLayout{Parts: []PartitionLayout{{Size: 50}, {Size: 50, Type: "82"}}}, "- 50\n- - 50\n  - \"82\""},
		{"phone home fields", PhoneHomePost{Fields: []PhoneHomeField{PhoneHomeFQDN}}, "- fqdn"},
		{"delay minutes", DelayMinutes(5), "5"},
		{"delay unset", DelayValue{}, "null"},
		{"condition bool", ConditionAlways(true), "true"},
		{"condition string", ConditionString("test -f /x"), "test -f /x"},
		{"condition unset", ConditionValue{}, "null"},
		{"deprecated bool", BoolOrStringDeprecated{Bool: Bool(true)}, "true"},
		{"deprecated string", BoolOrStringDeprecated{String: "true"}, "\"true\""},
		{"rsyslog unset", RsyslogConfigEntry{}, "null"},
		{"rsyslog file", RsyslogFile("a.conf", "x"), "content: x\nfilename: a.conf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := yaml.Marshal(tt.value)
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			if got := TrimmedYAML(out); got != tt.want {
				t.Fatalf("Marshal() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMarshalYAMLRejectsInvalidForms(t *testing.T) {
	tests := []struct {
		name  string
		value yaml.Marshaler
	}{
		{"bool and string", BoolOrStringValue{Bool: Bool(true), String: "x"}},
		{"int and bool and string", IntBoolStringValue{Int: Int(1), Bool: Bool(true), String: "x"}},
		{"string and list", StringOrStringSlice{String: "x", List: []string{"y"}}},
		{"string and int", StringOrInt{String: "x", Int: Int(1)}},
		{"string and null", NullableString{String: StringPtr("x"), Null: true}},
		{"command list and map", CommandCollection{List: []Command{ShellCommand("x")}, Map: CommandMap{"a": ShellCommand("x")}}},
		{"string list and map", StringCollection{List: []string{"x"}, Map: map[string]string{"a": "x"}}},
		{"hosts mode", ManageEtcHostsValue{Mode: "bad"}},
		{"locale name and enabled", LocaleValue{Name: "C", Enabled: Bool(true)}},
		{"resize enabled and mode", ResizeRootFSValue{Enabled: Bool(true), Mode: ResizeRootFSNoBlock}},
		{"empty command", Command{}},
		{"package without name", PackageSpec{}},
		{"package group without manager", ManagedPackageGroup{}},
		{"empty package entry", PackageEntry{}},
		{"group without name", GroupEntry{}},
		{"user without identity", UserEntry{}},
		{"mount without spec", MountEntry{}},
		{"partition without size", PartitionLayout{}},
		{"empty layout", DiskLayout{}},
		{"post all and fields", PhoneHomePost{All: true, Fields: []PhoneHomeField{PhoneHomeFQDN}}},
		{"delay now and minutes", DelayValue{Now: true, Minutes: Int(1)}},
		{"condition bool and string", ConditionValue{Bool: Bool(true), Command: &Command{String: "x"}, String: "x"}},
		{"deprecated bool and string", BoolOrStringDeprecated{Bool: Bool(true), String: "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if out, err := yaml.Marshal(tt.value); err == nil {
				t.Fatalf("Marshal() = %q, want error", out)
			}
		})
	}
}

func TestConfigMarshalAndString(t *testing.T) {
	valid := Config{Hostname: "web-01"}
	out, err := yaml.Marshal(map[string]any{"user_data": valid})
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if got, want := TrimmedYAML(out), "user_data:\n    hostname: web-01"; got != want {
		t.Fatalf("Marshal() = %q, want %q", got, want)
	}
	text, err := valid.String()
	if err != nil {
		t.Fatalf("String() error = %v", err)
	}
	if want := Header + "hostname: web-01\n"; text != want {
		t.Fatalf("String() = %q, want %q", text, want)
	}

	invalid := Config{PowerState: &PowerState{}}
	if _, err := yaml.Marshal(invalid); err == nil {
		t.Fatal("Marshal() returned nil error for invalid config")
	}
	if _, err := invalid.String(); err == nil {
		t.Fatal("String() returned nil error for invalid config")
	}
}

func TestRenderReturnsErrorForUnmarshalableExtra(t *testing.T) {
	if _, err := (Config{Extra: RawObject{"vendor": func() {}}}).Render(); err == nil {
		t.Fatal("Render() returned nil error for a value YAML cannot represent")
	}
}

func TestValidationErrorStrings(t *testing.T) {
	if got := (ValidationError{Message: "broken"}).Error(); got != "broken" {
		t.Fatalf("Error() without path = %q", got)
	}
	if got := (ValidationErrors{}).Error(); got != "validation failed" {
		t.Fatalf("Error() on empty collection = %q", got)
	}
}

// TestValidateReportsExactPaths checks the full set of reported paths, so both
// missing and spurious errors fail.
func TestValidateReportsExactPaths(t *testing.T) {
	ansibleWith := func(edit func(*AnsibleConfig)) Config {
		ansible := &AnsibleConfig{InstallMethod: AnsibleInstallMethodPip, PackageName: "ansible"}
		edit(ansible)
		return Config{Ansible: ansible}
	}
	both := &IntBoolStringValue{Int: Int(1), Bool: Bool(true)}
	tests := []struct {
		name string
		cfg  Config
		want []string
	}{
		{"extra empty name", Config{Extra: RawObject{"": 1}}, []string{"extra"}},
		{"locale both", Config{Locale: &LocaleValue{Name: "C", Enabled: Bool(true)}}, []string{"locale"}},
		{"locale unset", Config{Locale: &LocaleValue{}}, []string{"locale"}},
		{"packages", Config{Packages: []PackageEntry{Package(""), APTPackages(PackageSpec{}), SnapPackages(PackageSpec{}), APTPackages(), {}}},
			[]string{"packages[0]", "packages[1].apt[0]", "packages[2].snap[0]", "packages[3]", "packages[4]"}},
		{"apt", Config{APT: &APTConfig{DisableSuites: []string{""}, DebconfSelections: map[string]string{}, Sources: map[string]APTSource{"a": {}}}},
			[]string{"apt.disable_suites[0]", "apt.debconf_selections", "apt.sources.a"}},
		{"apt mirrors", Config{APT: &APTConfig{Primary: []APTMirrorConfig{
			{"arches": "amd64", "uri": "relative", "search": []any{"https://a.example", "relative", ""}, "search_dns": "yes", "keyid": 1, "bogus": 1},
			{"arches": []string{}},
		}}}, []string{"apt.primary[0].arches", "apt.primary[0].uri", "apt.primary[0].search[1]", "apt.primary[0].search[2]",
			"apt.primary[0].search_dns", "apt.primary[0].keyid", "apt.primary[0].bogus", "apt.primary[1].arches"}},
		{"apt pipelining both", Config{APTPipelining: both}, []string{"apt_pipelining"}},
		{"apt pipelining valid", Config{APTPipelining: IntValue(5)}, nil},
		{"snap empty", Config{Snap: &SnapConfig{}}, []string{"snap"}},
		{"snap empty collections", Config{Snap: &SnapConfig{Assertions: &StringCollection{}, Commands: &CommandCollection{}}},
			[]string{"snap.assertions", "snap.commands"}},
		{"snap maps", Config{Snap: &SnapConfig{Assertions: &StringCollection{Map: map[string]string{"a": "x"}},
			Commands: &CommandCollection{Map: CommandMap{"ok": ShellCommand("x"), "bad": {}, "arg": ExecCommand("snap", "")}}}},
			[]string{"snap.commands.bad", "snap.commands.arg[1]"}},
		{"yum dir only", Config{YumRepoDir: "/etc/yum.repos.d"}, []string{"yum_repo_dir"}},
		{"yum uris and options", Config{YumRepos: YumRepos{"a": {BaseURL: "x", Metalink: "x", MirrorList: "x", Options: map[string]any{"nil": nil}}}},
			[]string{"yum_repos.a.baseurl", "yum_repos.a.metalink", "yum_repos.a.mirrorlist", "yum_repos.a.nil"}},
		{"yum empty option", Config{YumRepos: YumRepos{"a": {BaseURL: "https://a.example", Options: map[string]any{"": 1}}}},
			[]string{"yum_repos.a", "yum_repos.a"}},
		{"zypper", Config{Zypper: &ZypperConfig{}}, []string{"zypper"}},
		{"zypper uri", Config{Zypper: &ZypperConfig{Repos: []ZypperRepo{{ID: "a", BaseURL: "x"}}}}, []string{"zypper.repos[0].baseurl"}},
		{"commands", Config{BootCmd: []Command{NullCommand(), {}, ExecCommand("a", "")}}, []string{"bootcmd[0]", "bootcmd[1]", "bootcmd[2][1]"}},
		{"write_files source", Config{WriteFiles: []WriteFile{{Path: "/a", Source: &WriteFileSource{}}, {Path: "/b", Source: &WriteFileSource{URI: "file:relative"}}}},
			[]string{"write_files[0].source.uri", "write_files[1].source.uri"}},
		{"groups", Config{Groups: []GroupEntry{Group(""), Group("a", "")}}, []string{"groups[0]", "groups[1].members[0]"}},
		{"users", Config{Users: []UserEntry{{}, {Name: "a", SSHRedirectUser: Bool(true), SSHImportID: []string{"gh:a"}}}},
			[]string{"users[0]", "users[1].ssh_import_id"}},
		{"chpasswd", Config{ChPasswd: &ChPasswd{Users: []PasswordUser{
			{Password: "x"}, {Name: "a"}, {Name: "b", Type: PasswordTypeRandom, Password: "x"}, {Name: "c", Type: "bad"}, {Name: "d", Type: PasswordTypeRandom}}}},
			[]string{"chpasswd.users[0].name", "chpasswd.users[1].password", "chpasswd.users[2].password", "chpasswd.users[3].type"}},
		{"ssh", Config{SSHGenKeyTypes: []SSHKeyType{"dsa"}, SSHAuthorizedKeys: []string{""}, SSHImportID: []string{""},
			SSHPWAuth: &BoolOrStringValue{}, SSHKeys: &SSHKeys{}, SSHConsole: &SSHConsoleConfig{}},
			[]string{"ssh_genkeytypes[0]", "ssh_authorized_keys[0]", "ssh_import_id[0]", "ssh_pwauth", "ssh_keys", "ssh.emit_keys_to_console"}},
		{"ssh_pwauth both", Config{SSHPWAuth: &BoolOrStringValue{Bool: Bool(true), String: "yes"}}, []string{"ssh_pwauth"}},
		{"ssh_keys valid", Config{SSHKeys: &SSHKeys{RSACertificate: "x"}}, nil},
		{"ca_certs", Config{CACerts: &CACertsConfig{}}, []string{"ca_certs"}},
		{"ca_certs empty entry", Config{CACerts: &CACertsConfig{Trusted: []string{""}}}, []string{"ca_certs.trusted[0]"}},
		{"mounts", Config{Mounts: []MountEntry{{}}, MountDefaultFields: &MountDefaults{StringPtr("")}}, []string{"mounts[0]", "mount_default_fields[0]"}},
		{"swap", Config{Swap: &SwapDefinition{Size: &SizeOrValue{}, MaxSize: AutoSize()}}, []string{"swap.size", "swap.maxsize"}},
		{"swap values", Config{Swap: &SwapDefinition{Size: HumanSize("1 GB"), MaxSize: BytesSize(-1)}}, []string{"swap.size", "swap.maxsize"}},
		{"disks", Config{DeviceAliases: map[string]string{"a": ""}, DiskSetup: DiskSetupMap{"b": {}, "c": {TableType: "bad", Layout: RemoveLayout()}}},
			[]string{"device_aliases.a", "disk_setup.b.layout", "disk_setup.c.table_type"}},
		{"filesystems", Config{FSSetup: []FilesystemSetup{
			{},
			{Device: "/dev/sda1", Filesystem: "ext4", Partition: &StringOrInt{String: "auto", Int: Int(1)}, ExtraOpts: &StringOrStringSlice{String: "a", List: []string{"b"}}},
			{Device: "/dev/sda2", Filesystem: "ext4", Partition: &StringOrInt{Int: Int(1)}, ExtraOpts: &StringOrStringSlice{List: []string{"b"}}},
			{Device: "/dev/sda3", Filesystem: "ext4", Partition: &StringOrInt{String: "none"}},
		}}, []string{"fs_setup[0].device", "fs_setup[0].filesystem", "fs_setup[1].partition", "fs_setup[1].extra_opts"}},
		{"phone_home", Config{PhoneHome: &PhoneHomeConfig{Tries: Int(-1), Post: &PhoneHomePost{}}},
			[]string{"phone_home.url", "phone_home.tries", "phone_home.post"}},
		{"phone_home all and fields", Config{PhoneHome: &PhoneHomeConfig{URL: "https://a.example", Post: &PhoneHomePost{All: true, Fields: []PhoneHomeField{PhoneHomeFQDN}}}},
			[]string{"phone_home.post"}},
		{"phone_home without post", Config{PhoneHome: &PhoneHomeConfig{URL: "https://a.example"}}, nil},
		{"power_state", Config{PowerState: &PowerState{Mode: "bad", Delay: &DelayValue{}, Timeout: Int(-1), Condition: &ConditionValue{Bool: Bool(true), String: "x"}}},
			[]string{"power_state.mode", "power_state.delay", "power_state.timeout", "power_state.condition"}},
		{"power_state delay", Config{PowerState: &PowerState{Mode: Halt, Delay: &DelayValue{Now: true, Minutes: Int(-1)}}},
			[]string{"power_state.delay", "power_state.delay"}},
		{"power_state condition command", Config{PowerState: &PowerState{Mode: Halt, Condition: ConditionCommand(NullCommand())}}, []string{"power_state.condition"}},
		{"growpart", Config{GrowPart: &GrowPartConfig{Mode: "bad", Devices: []string{""}}}, []string{"growpart.mode", "growpart.devices[0]"}},
		{"resize both", Config{ResizeRootFS: &ResizeRootFSValue{Enabled: Bool(true), Mode: "bad"}}, []string{"resize_rootfs", "resize_rootfs"}},
		{"resize unset", Config{ResizeRootFS: &ResizeRootFSValue{}}, []string{"resize_rootfs"}},
		{"system", Config{ByobuByDefault: "bad", Fan: &FanConfig{}, Updates: &HotplugUpdates{Network: &HotplugNetworkConfig{}}, Keyboard: &KeyboardConfig{},
			RandomSeed: &RandomSeedConfig{Encoding: "bad"}, WireGuard: &WireGuardConfig{}},
			[]string{"byobu_by_default", "fan.config", "updates.network.when", "keyboard.layout", "random_seed.encoding", "wireguard.interfaces"}},
		{"grub both", Config{GrubDpkg: &GrubDpkgConfig{GrubPCInstallDevicesEmpty: &BoolOrStringDeprecated{Bool: Bool(true), String: "x"}}},
			[]string{"grub_dpkg.grub-pc/install_devices_empty"}},
		{"grub bool", Config{GrubDpkg: &GrubDpkgConfig{GrubPCInstallDevicesEmpty: &BoolOrStringDeprecated{Bool: Bool(true)}}}, nil},
		{"grub string", Config{GrubDpkg: &GrubDpkgConfig{GrubPCInstallDevicesEmpty: &BoolOrStringDeprecated{String: "true"}}}, nil},
		{"ansible method", ansibleWith(func(a *AnsibleConfig) { a.InstallMethod = "bad" }), []string{"ansible.install_method"}},
		{"ansible sections", ansibleWith(func(a *AnsibleConfig) {
			a.Pull, a.Galaxy, a.SetupController = &AnsiblePull{}, &AnsibleGalaxy{}, &AnsibleSetupController{}
		}), []string{"ansible.pull.url", "ansible.pull.playbook_name", "ansible.galaxy.actions", "ansible.setup_controller"}},
		{"ansible repository", ansibleWith(func(a *AnsibleConfig) {
			a.SetupController = &AnsibleSetupController{Repositories: []AnsibleRepository{{}}}
		}), []string{"ansible.setup_controller.repositories[0].path", "ansible.setup_controller.repositories[0].source"}},
		{"chef empty", Config{Chef: &ChefConfig{}}, []string{"chef", "chef.server_url", "chef.validation_name"}},
		{"chef enums", Config{Chef: &ChefConfig{ServerURL: "https://a.example", ValidationName: "v", InstallType: "bad", ChefLicense: "bad"}},
			[]string{"chef.install_type", "chef.chef_license"}},
		{"landscape", Config{Landscape: &LandscapeConfig{Client: &LandscapeClient{LogLevel: "bad"}}},
			[]string{"landscape.client.account_name", "landscape.client.computer_title", "landscape.client.log_level"}},
		{"lxd empty", Config{LXD: &LXDConfig{}}, []string{"lxd"}},
		{"lxd", Config{LXD: &LXDConfig{Preseed: "x", Init: &LXDInit{StorageBackend: "bad"}, Bridge: &LXDBridge{IPv4Address: "192.0.2.1", IPv6Address: "2001:db8::1"}}},
			[]string{"lxd", "lxd.init.storage_backend", "lxd.bridge.mode", "lxd.bridge.ipv4_netmask", "lxd.bridge.ipv6_netmask"}},
		{"lxd bridge mode", Config{LXD: &LXDConfig{Init: &LXDInit{StorageBackend: LXDStorageBackendZFS}, Bridge: &LXDBridge{Mode: "bad"}}}, []string{"lxd.bridge.mode"}},
		{"puppet", Config{Puppet: &PuppetConfig{InstallType: "bad"}}, []string{"puppet.install_type"}},
		{"rh_subscription mixed", Config{RHSubscription: &RHSubscriptionConfig{Username: "a", Org: "b", ServiceLevel: "x"}},
			[]string{"rh_subscription", "rh_subscription", "rh_subscription", "rh_subscription.service-level"}},
		{"rsyslog", Config{Rsyslog: &RsyslogConfig{ServiceReloadCommand: &StringOrStringSlice{String: "bad"}, Configs: []RsyslogConfigEntry{{}},
			Remotes: map[string]string{"comment": "# only", "words": "a b c", "port": "host:bad"}}},
			[]string{"rsyslog.service_reload_command", "rsyslog.configs[0].content", "rsyslog.remotes.comment", "rsyslog.remotes.words", "rsyslog.remotes.port"}},
		{"rsyslog valid remotes", Config{Rsyslog: &RsyslogConfig{Remotes: map[string]string{
			"filter": "*.* @@192.0.2.1:514 # main", "v6": "@[2001:db8::1]:514"}}}, nil},
		{"ntp", Config{NTP: &NTPConfig{"servers": "a", "peers": []string{""}, "ntp_client": 1, "bogus": 1, "config": "x"}},
			[]string{"ntp.servers", "ntp.peers[0]", "ntp.ntp_client", "ntp.bogus", "ntp.config"}},
		{"ntp empty config", Config{NTP: &NTPConfig{"config": map[string]any{}}}, []string{"ntp.config"}},
		{"ntp config", Config{NTP: &NTPConfig{"config": map[string]any{"template": 1, "bogus": 1}}}, []string{"ntp.config.template", "ntp.config.bogus"}},
		{"ntp hostnames", Config{NTP: &NTPConfig{"servers": []string{"192.0.2.1", "2001:db8::1", "ntp.example.com.", "a..b", "-a", "a_b", ".", strings.Repeat("a", 64)}}},
			[]string{"ntp.servers[3]", "ntp.servers[4]", "ntp.servers[5]", "ntp.servers[6]", "ntp.servers[7]"}},
		{"ubuntu_pro", Config{UbuntuPro: &UbuntuProConfig{Config: &UbuntuProSettings{HTTPProxy: StringSetting("x"), HTTPSProxy: NullSetting()}}},
			[]string{"ubuntu_pro.config.http_proxy"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			if err := tt.cfg.Validate(); err != nil {
				var errs ValidationErrors
				if !errors.As(err, &errs) {
					t.Fatalf("Validate() returned %T, want ValidationErrors", err)
				}
				for _, e := range errs {
					got = append(got, e.Path)
				}
			}
			want := slices.Clone(tt.want)
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("Validate() paths =\n%q, want\n%q", got, want)
			}
		})
	}
}
