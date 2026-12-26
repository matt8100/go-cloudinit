package cloudinit

import (
	"errors"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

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
		User: DefaultUserReference("ops"),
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

// awkwardStrings are strings that a YAML emitter can write in a form cloud-init
// reads back as something else.
var awkwardStrings = []string{
	"\n[Unit]\nDescription=x\n", "\n# comment\n", "  lead\nx\n", "\n\n", "\ttab\nx", "trailing \nx\n\n", "a\r\nb\r\n",
	"=", "<<", "~", "null", "yes", "0644", "1_000", "0b1", "0x1F", "0x_", "1:30", "1.", ".5", "-.5", ".9_", "1e3", ".inf", ".nan",
	"2024-01-02", "2024-13-45", "2001-12-14 21:59:43.10 -5", "- x", "a: b", "# x", "é\u2028\nx", "",
}

func TestRenderedStringsRoundTrip(t *testing.T) {
	cfg := Config{
		RunCmd:     []Command{ExecCommand(append([]string{"test"}, awkwardStrings...)...)},
		WriteFiles: []WriteFile{{Path: "/x", Content: awkwardStrings[0]}},
		Extra:      RawObject{"vendor": map[string]any{"list": []any{[]any{awkwardStrings[1]}}, "<<": map[string]any{"=": "<<"}}},
	}
	type document struct {
		RunCmd     [][]string `yaml:"runcmd"`
		WriteFiles []struct{ Content string }
		Vendor     yaml.Node
	}
	check := func(t *testing.T, out []byte, got document) {
		t.Helper()
		if len(got.RunCmd) != 1 || !slices.Equal(got.RunCmd[0][1:], awkwardStrings) {
			t.Errorf("runcmd = %q, want %q\n%s", got.RunCmd, awkwardStrings, out)
		}
		for _, plain := range []string{"- =\n", "- <<\n", "- 2024-13-45\n", "- 2001-12-14", "<<:", "=:", "!!"} {
			if strings.Contains(string(out), plain) {
				t.Errorf("output contains unquoted %q, which YAML 1.1 does not read as a string\n%s", plain, out)
			}
		}
	}

	rendered, err := cfg.Render()
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	var got document
	if err := yaml.Unmarshal(rendered, &got); err != nil {
		t.Fatalf("rendered YAML failed to parse: %v\n%s", err, rendered)
	}
	check(t, rendered, got)

	embedded, err := yaml.Marshal(map[string]any{"items": []any{cfg}})
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var outer struct{ Items []document }
	if err := yaml.Unmarshal(embedded, &outer); err != nil || len(outer.Items) != 1 {
		t.Fatalf("embedded YAML failed to parse: %v\n%s", err, embedded)
	}
	check(t, embedded, outer.Items[0])
}

func TestUntypedValuesRender(t *testing.T) {
	var vendor yaml.Node
	if err := yaml.Unmarshal([]byte("base: &b {x: 1}\nuse:\n    <<: *b\n    y: 2\nlist:\n    <<: [{z: 1}, *b]\nstrings: ['yes', '12:30', 'a, b']\nplain: yes\ntime: 12:30\n"), &vendor); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		value any
		want  string
	}{
		{float64(1000000), "1000000"},
		{float64(-3e9), "-3000000000"},
		{2.5e6, "2500000"},
		{1e-5, "1.0e-05"},
		{1e100, "1.0e+100"},
		{1.25e-7, "1.25e-07"},
		{0.5, "0.5"},
		{time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC), "2024-01-02T03:04:05Z"},
		{math.Inf(1), ".inf"},
		{"{{ ds['a'][\"b\"] }}.example", "|-\n    {{ ds['a'][\"b\"] }}.example"},
		{"{% if v1.region == 'us' %}x{% endif %}", "|-\n    {% if v1.region == 'us' %}x{% endif %}"},
		{[]any{[]string{"{{ ds['a'] }}"}}, "- - |-\n        {{ ds['a'] }}"},
		{" {{ ds['a'] }}", `" {{ ds['a'] }}"`},
		{"'a'", "'''a'''"},
		{vendor.Content[0], "base: &b {x: 1}\n    use:\n        <<: *b\n        y: 2\n    list:\n        <<: [{z: 1}, *b]\n    strings: ['yes', '12:30', 'a, b']\n    plain: yes\n    time: 12:30"},
	}
	for _, tt := range tests {
		rendered, err := Config{Extra: RawObject{"v": tt.value}}.Render()
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		if got := strings.TrimPrefix(TrimmedYAML(rendered), Header+"v:"); strings.TrimSpace(got) != tt.want {
			t.Errorf("Render() value = %q, want %q", strings.TrimSpace(got), tt.want)
		}
	}
}

func TestValidateURI(t *testing.T) {
	for value, want := range map[string]bool{
		"https://a.example/x?y=%20#z":                 true,
		"https://a.example/$releasever/os/":           true,
		"http://[2001:db8::1]:8080/":                  true,
		"http://my.example.com/{{ v1.instance_id }}/": true,
		"https://{{ v1.region }}.example/":            true,
		"https://a.example/a b":                       false,
		"https://münchen.example/":                    false,
		"https://a.example/{x}":                       false,
		"https://a.example/a|b":                       false,
		`http://a.example/\x`:                         false,
		"file:///x y":                                 false,
		"https://a.example/?q=%zz":                    false,
		"https://a.example/[x]":                       false,
		"https://a.example:80;x/":                     false,
		"https://user:pw@a.example:8443/x":            true,
		"https://a.example/#a#b":                      false,
		"":                                            false,
	} {
		if got := validateURI(value); got != want {
			t.Errorf("validateURI(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestNoUsersRendersEmptyList(t *testing.T) {
	tests := []struct {
		cfg  Config
		want string
	}{
		{Config{}, "{}\n"},
		{Config{NoUsers: true}, "users: []\n"},
		{Config{Hostname: "a", NoUsers: true}, "hostname: a\nusers: []\n"},
		{Config{Hostname: "a", Users: []UserEntry{}}, "hostname: a\n"},
	}
	for _, tt := range tests {
		rendered, err := tt.cfg.Render()
		if err != nil {
			t.Fatalf("Render() error = %v", err)
		}
		if got := strings.TrimPrefix(string(rendered), Header); got != tt.want {
			t.Errorf("Render() = %q, want %q", got, tt.want)
		}
		embedded, err := yaml.Marshal(tt.cfg)
		if err != nil {
			t.Fatalf("yaml.Marshal() error = %v", err)
		}
		if string(embedded) != tt.want {
			t.Errorf("yaml.Marshal() = %q, want %q", embedded, tt.want)
		}
	}
}

func TestValidationErrorOrderIsStable(t *testing.T) {
	cfg := Config{DiskSetup: DiskSetupMap{"a": {}, "b": {}, "c": {}, "d": {}}, NTP: &NTPConfig{"x": 1, "y": 1, "z": 1}}
	want := cfg.Validate().Error()
	for range 50 {
		if got := cfg.Validate().Error(); got != want {
			t.Fatalf("Validate() order changed:\n%s\nwas:\n%s", got, want)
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

func TestSupportedModulesMatchConfigFields(t *testing.T) {
	var want []string
	for _, field := range reflect.VisibleFields(reflect.TypeOf(Config{})) {
		if key, _, _ := strings.Cut(field.Tag.Get("yaml"), ","); key != "" && key != "-" {
			want = append(want, key)
		}
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(SupportedModuleSet())); !slices.Equal(got, want) {
		t.Fatalf("SupportedModules =\n%q, want Config keys\n%q", got, want)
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

func expandedModulesConfig() Config {
	return Config{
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
				List: []Command{ShellCommand("snap install hello-world")},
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
}

func TestAdditionalModulesRenderAndValidate(t *testing.T) {
	rendered, err := expandedModulesConfig().Render()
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
		{"string slice unset", StringOrStringSlice{}},
		{"string or int unset", StringOrInt{}},
		{"deprecated unset", BoolOrStringDeprecated{}},
		{"user name and snapuser", UserEntry{Name: "alice", SnapUser: "alice-snap"}},
		{"reference with fields", UserEntry{Reference: "default", Groups: []string{"sudo"}}},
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
		{"package group without packages", ManagedPackageGroup{}},
		{"empty package entry", PackageEntry{}},
		{"group without name", GroupEntry{}},
		{"user without identity", UserEntry{}},
		{"mount without spec", MountEntry{}},
		{"mount with gap", MountEntry{Spec: "a", File: "/mnt", Options: "defaults"}},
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

func TestUnmarshalableExtraReturnsErrorInsteadOfPanicking(t *testing.T) {
	cfg := Config{Extra: RawObject{"vendor": func() {}}}
	if _, err := cfg.Render(); err == nil {
		t.Fatal("Render() returned nil error for a value YAML cannot represent")
	}
	if _, err := yaml.Marshal(map[string]any{"user_data": cfg}); err == nil {
		t.Fatal("Marshal() returned nil error for a value YAML cannot represent")
	}
}

func TestValidationErrorStrings(t *testing.T) {
	if got := (ValidationError{Message: "broken"}).Error(); got != "broken" {
		t.Fatalf("Error() without path = %q", got)
	}
	if got := (ValidationErrors{{"a", "b"}, {"c", "d"}}).Error(); got != "a: b\nc: d" {
		t.Fatalf("Error() = %q", got)
	}
	if got := (ValidationErrors{}).Error(); got != "validation failed" {
		t.Fatalf("Error() on empty collection = %q", got)
	}
}

func make5Parts() []PartitionLayout { return slices.Repeat([]PartitionLayout{{Size: 20}}, 5) }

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
		{"extra supported module", Config{Extra: RawObject{"hostname": "vendor-host"}}, []string{"extra.hostname"}},
		{"manage_etc_hosts", Config{ManageEtcHosts: &ManageEtcHostsValue{Mode: "invalid"}}, []string{"manage_etc_hosts"}},
		{"write_files", Config{WriteFiles: []WriteFile{{Encoding: "rot13"}, {Path: "/a", Source: &WriteFileSource{URI: "file:///var/lib/cloud/source.txt"}}}},
			[]string{"write_files[0].path", "write_files[0].encoding"}},
		{"phone_home invalid", Config{PhoneHome: &PhoneHomeConfig{URL: "not-a-url", Post: &PhoneHomePost{Fields: []PhoneHomeField{"bad_field"}}}},
			[]string{"phone_home.url", "phone_home.post[0]"}},
		{"power_state without mode", Config{PowerState: &PowerState{}}, []string{"power_state.mode"}},
		{"apt empty", Config{APT: &APTConfig{}}, []string{"apt"}},
		{"apt duplicate suites", Config{APT: &APTConfig{DisableSuites: []string{"updates", "updates"}}}, []string{"apt.disable_suites[1]"}},
		{"apt empty keys", Config{APT: &APTConfig{DebconfSelections: map[string]string{"": "x"}, Sources: map[string]APTSource{"": {Source: "x"}}}},
			[]string{"apt.debconf_selections", "apt.sources"}},
		{"apt mirror types", Config{APT: &APTConfig{Primary: []APTMirrorConfig{{"uri": 1}, {"arches": []string{"default"}, "uri": "mirror+file:///etc/apt/mirrors/ubuntu.list"}}}},
			[]string{"apt.primary[0].arches", "apt.primary[0].uri"}},
		{"apt pipelining string", Config{APTPipelining: IntStringValue("invalid")}, []string{"apt_pipelining"}},
		{"apk_repos", Config{APKRepos: &APKReposConfig{}}, []string{"apk_repos"}},
		{"apk_repos version", Config{APKRepos: &APKReposConfig{AlpineRepo: &AlpineRepo{}}}, []string{"apk_repos.alpine_repo.version"}},
		{"snap both forms", Config{Snap: &SnapConfig{
			Assertions: &StringCollection{List: []string{"a"}, Map: map[string]string{"a": "a"}},
			Commands:   &CommandCollection{List: []Command{ShellCommand("x")}, Map: CommandMap{"a": ShellCommand("x")}}}},
			[]string{"snap.assertions", "snap.commands"}},
		{"snap duplicates", Config{Snap: &SnapConfig{Assertions: &StringCollection{List: []string{"a", "a"}}}}, []string{"snap.assertions[1]"}},
		{"yum inline conflict", Config{YumRepos: YumRepos{"epel": {BaseURL: "https://a.example", Options: map[string]any{"enabled": "yes"}}}}, []string{"yum_repos.epel.enabled"}},
		{"yum option type", Config{YumRepos: YumRepos{"epel": {BaseURL: "https://a.example", Options: map[string]any{"gpgcheck": []int{1}}}}}, []string{"yum_repos.epel.gpgcheck"}},
		{"yum names", Config{YumRepos: YumRepos{"": {BaseURL: "https://a.example"}, "epel": {BaseURL: "https://a.example", Options: map[string]any{"bad-opt": true}}, "bad": {}}},
			[]string{"yum_repos", "yum_repos.epel.bad-opt", "yum_repos.bad"}},
		{"zypper repos", Config{Zypper: &ZypperConfig{Repos: []ZypperRepo{{}, {ID: "base", BaseURL: "https://a.example", Options: map[string]any{"id": "shadow"}}}}},
			[]string{"zypper.repos[0].id", "zypper.repos[0].baseurl", "zypper.repos[1].id"}},
		{"conflicting null command", Config{RunCmd: []Command{{Null: true, String: "echo hi"}}}, []string{"runcmd[0]"}},
		{"user conflicts", Config{Users: []UserEntry{
			{Reference: "default", Groups: []string{"sudo"}},
			{Name: "a", SnapUser: "b"},
			{Name: "a", SSHRedirectUser: Bool(true), SSHAuthorizedKeys: []string{"x"}},
			{Name: "a", NoCreateHome: Bool(true), SSHAuthorizedKeys: []string{"x"}},
			{Name: "a", System: Bool(true), SSHImportID: []string{"gh:a"}},
			{Name: "a", NoCreateHome: Bool(true), SSHRedirectUser: Bool(true)},
		}}, []string{"users[0]", "users[1]", "users[2].ssh_authorized_keys", "users[3].ssh_authorized_keys", "users[4].ssh_import_id", "users[5].ssh_redirect_user"}},
		{"resolv_conf unmanaged", Config{ResolvConf: &ResolvConfConfig{}}, []string{"manage_resolv_conf"}},
		{"resolv_conf disabled", Config{ManageResolvConf: Bool(false), ResolvConf: &ResolvConfConfig{Nameservers: []string{"1.1.1.1"}}}, []string{"manage_resolv_conf"}},
		{"ssh duplicate blacklists", Config{SSHKeyConsoleBlacklist: []string{"rsa", "rsa"}, SSHFPConsoleBlacklist: []string{"sha256", "sha256"}},
			[]string{"ssh_key_console_blacklist[1]", "ssh_fp_console_blacklist[1]"}},
		{"random_seed required command", Config{RandomSeed: &RandomSeedConfig{CommandRequired: Bool(true)}}, []string{"random_seed.command"}},
		{"random_seed empty command", Config{RandomSeed: &RandomSeedConfig{Command: []string{"", ""}}}, []string{"random_seed.command[0]"}},
		{"swap without filename", Config{Swap: &SwapDefinition{Size: AutoSize()}}, nil},
		{"disk keys", Config{DeviceAliases: map[string]string{"": "/dev/sda"}, DiskSetup: DiskSetupMap{"": {Layout: &DiskLayout{Parts: []PartitionLayout{{Size: 50}}}}}},
			[]string{"device_aliases", "disk_setup"}},
		{"disk layouts", Config{DiskSetup: DiskSetupMap{
			"empty":    {Layout: &DiskLayout{}},
			"mixed":    {Layout: &DiskLayout{Enabled: Bool(true), Parts: []PartitionLayout{{Size: 50}}}},
			"badparts": {Layout: &DiskLayout{Parts: []PartitionLayout{{Size: 0}}}},
		}}, []string{"disk_setup.empty.layout", "disk_setup.mixed.layout", "disk_setup.badparts.layout[0]"}},
		{"disk partition count", Config{DiskSetup: DiskSetupMap{
			"default": {Layout: &DiskLayout{Parts: make5Parts()}},
			"gpt":     {TableType: "gpt", Layout: &DiskLayout{Parts: make5Parts()}},
		}}, []string{"disk_setup.default.layout"}},
		{"user empty items", Config{User: &UserEntry{Name: "a", Doas: []string{""}, Groups: []string{""}, SSHAuthorizedKeys: []string{""}, SSHImportID: []string{""}, Sudo: []string{"x", ""}}},
			[]string{"user.doas[0]", "user.groups[0]", "user.ssh_authorized_keys[0]", "user.ssh_import_id", "user.ssh_import_id[0]", "user.sudo[1]"}},
		{"filesystem unions", Config{FSSetup: []FilesystemSetup{
			{Device: "/dev/sda1", Filesystem: "ext4", Partition: &StringOrInt{String: "foo"}},
			{Device: "/dev/sda1", Filesystem: "ext4", Partition: &StringOrInt{}, ExtraOpts: &StringOrStringSlice{}},
			{Device: "/dev/sda1", Cmd: &StringOrStringSlice{String: "mkfs.custom %(device)s"}},
		}}, []string{"fs_setup[0].partition", "fs_setup[1].partition", "fs_setup[1].extra_opts"}},
		{"grub empty", Config{GrubDpkg: &GrubDpkgConfig{GrubPCInstallDevicesEmpty: &BoolOrStringDeprecated{}}}, []string{"grub_dpkg.grub-pc/install_devices_empty"}},
		{"hotplug value", Config{Updates: &HotplugUpdates{Network: &HotplugNetworkConfig{When: []string{"bogus"}}}}, []string{"updates.network.when[0]"}},
		{"drivers and autoinstall", Config{Drivers: &UbuntuDriversConfig{Nvidia: &NVIDIADrivers{}}, Autoinstall: &UbuntuAutoinstallConfig{}},
			[]string{"drivers.nvidia.license-accepted", "autoinstall.version"}},
		{"ansible empty", Config{Ansible: &AnsibleConfig{}}, []string{"ansible.install_method", "ansible.package_name"}},
		{"ansible runs", ansibleWith(func(a *AnsibleConfig) {
			a.SetupController = &AnsibleSetupController{RunAnsible: []AnsibleRun{
				{ModuleName: "ping"},
				{PlaybookDir: "/srv", PlaybookName: "site.yml", Timeout: Int(-1), Background: Int(-1), Poll: Int(-1), Forks: Int(-1)},
			}}
		}), []string{"ansible.setup_controller.run_ansible[0].playbook_dir", "ansible.setup_controller.run_ansible[0].playbook_name",
			"ansible.setup_controller.run_ansible[1].timeout", "ansible.setup_controller.run_ansible[1].background",
			"ansible.setup_controller.run_ansible[1].poll", "ansible.setup_controller.run_ansible[1].forks"}},
		{"wireguard", Config{WireGuard: &WireGuardConfig{Interfaces: []WireGuardInterface{{}}, ReadinessProbe: []string{"x", "x"}}},
			[]string{"wireguard.interfaces[0].name", "wireguard.interfaces[0].config_path", "wireguard.interfaces[0].content", "wireguard.readinessprobe[1]"}},
		{"rsyslog invalid", Config{Rsyslog: &RsyslogConfig{ServiceReloadCommand: &StringOrStringSlice{}, Remotes: map[string]string{"bad": "@@", "unset": ""}, Packages: []string{"rsyslog", "rsyslog"}}},
			[]string{"rsyslog.service_reload_command", "rsyslog.remotes.bad", "rsyslog.packages[1]"}},
		{"spacewalk without server", Config{Spacewalk: &SpacewalkConfig{ActivationKey: "x"}}, nil},
		{"landscape without client", Config{Landscape: &LandscapeConfig{}}, []string{"landscape.client"}},
		{"landscape tags", Config{Landscape: &LandscapeConfig{Client: &LandscapeClient{AccountName: "a", ComputerTitle: "b", Tags: "bad tag"}}}, []string{"landscape.client.tags"}},
		{"chef incomplete", Config{Chef: &ChefConfig{InstallType: ChefInstallTypeOmnibus}}, []string{"chef.server_url", "chef.validation_name"}},
		{"chef duplicate directories", Config{Chef: &ChefConfig{ServerURL: "https://a.example", ValidationName: "v", Directories: []string{"/etc/chef", "/etc/chef"}}},
			[]string{"chef.directories[1]"}},
		{"rh_subscription repos only", Config{RHSubscription: &RHSubscriptionConfig{EnableRepo: []string{"rhel-9-baseos-rpms"}}}, nil},
		{"lxd mtu", Config{LXD: &LXDConfig{Bridge: &LXDBridge{Mode: LXDBridgeModeNew, MTU: Int(-2)}}}, []string{"lxd.bridge.mtu"}},
		{"mcollective extra type", Config{MCollective: &MCollectiveConfig{Conf: &MCollectiveConf{PublicCert: "cert", Extra: RawObject{"foo": []string{"bar"}}}}},
			[]string{"mcollective.conf.foo"}},
		{"ubuntu_pro proxies", Config{UbuntuPro: &UbuntuProConfig{Config: &UbuntuProSettings{
			HTTPProxy: StringSetting("ftp://proxy.example:21"), HTTPSProxy: &NullableString{String: StringPtr("https://proxy.example"), Null: true}}}},
			[]string{"ubuntu_pro.config.http_proxy", "ubuntu_pro.config.https_proxy"}},
		{"ntp types", Config{NTP: &NTPConfig{"enabled": "no", "servers": []any{1}, "ntp_client": "bogus", "config": map[string]any{"confpath": "/x"}, "pools": []string{"http://bad"}}},
			[]string{"ntp.enabled", "ntp.servers[0]", "ntp.ntp_client", "ntp.pools[0]"}},
		{"ntp custom client", Config{NTP: &NTPConfig{"ntp_client": "mine", "config": map[string]any{
			"confpath": "/etc/mine.conf", "check_exe": "mined", "packages": []string{"mine"}, "service_name": "mine", "template": "x"}}}, nil},
		{"ntp custom client without config", Config{NTP: &NTPConfig{"ntp_client": "mine"}}, []string{"ntp.ntp_client"}},
		{"ntp named map", Config{NTP: &NTPConfig{"config": map[string]string{"check_exe": "ntpd"}}}, nil},
		{"ntp duplicates", Config{NTP: &NTPConfig{"servers": []string{"a", "a"}, "pools": []string{"a", "a"}, "peers": []string{"a", "a"}, "allow": []string{"a", "a"},
			"config": map[string]any{"packages": []string{"chrony", "chrony"}}}},
			[]string{"ntp.servers[1]", "ntp.pools[1]", "ntp.peers[1]", "ntp.allow[1]", "ntp.config.packages[1]"}},
		{"extra empty name", Config{Extra: RawObject{"": 1}}, []string{"extra"}},
		{"locale both", Config{Locale: &LocaleValue{Name: "C", Enabled: Bool(true)}}, []string{"locale"}},
		{"locale true", Config{Locale: LocaleEnabled(true)}, []string{"locale"}},
		{"binary commands", Config{RunCmd: []Command{ShellCommand("echo \xff"), ExecCommand("echo", "\xff")}, WriteFiles: []WriteFile{{Path: "/a", Content: "\x1f\x8b\xff"}}},
			[]string{"runcmd[0]", "runcmd[1][1]"}},
		{"yum percent", Config{YumRepos: YumRepos{"a": {BaseURL: "https://a.example/x%20y", Name: "100%", Options: map[string]any{"password": "a%b"}}}},
			[]string{"yum_repos.a.baseurl", "yum_repos.a.name", "yum_repos.a.password"}},
		{"ntp custom client empty values", Config{NTP: &NTPConfig{"ntp_client": "mine", "config": map[string]any{
			"confpath": "/x", "check_exe": "mined", "packages": []string{}, "service_name": "mine", "template": ""}}}, []string{"ntp.ntp_client"}},
		{"ntp empty confpath", Config{NTP: &NTPConfig{"config": map[string]any{"confpath": ""}}}, []string{"ntp.config.confpath"}},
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
		{"apt pipelining false", Config{APTPipelining: IntBoolValue(false)}, nil},
		{"apt pipelining true", Config{APTPipelining: IntBoolValue(true)}, []string{"apt_pipelining"}},
		{"apt pipelining depth", Config{APTPipelining: IntValue(6)}, []string{"apt_pipelining"}},
		{"snap empty", Config{Snap: &SnapConfig{}}, []string{"snap"}},
		{"snap empty collections", Config{Snap: &SnapConfig{Assertions: &StringCollection{}, Commands: &CommandCollection{}}},
			[]string{"snap.assertions", "snap.commands"}},
		{"snap maps", Config{Snap: &SnapConfig{Assertions: &StringCollection{Map: map[string]string{"a": "x"}},
			Commands: &CommandCollection{Map: CommandMap{"ok": ShellCommand("x"), "bad": {}, "arg": ExecCommand("", "x")}}}},
			[]string{"snap.commands.bad", "snap.commands.arg[0]"}},
		{"yum dir only", Config{YumRepoDir: "/etc/yum.repos.d"}, []string{"yum_repo_dir"}},
		{"yum uris and options", Config{YumRepos: YumRepos{"a": {BaseURL: "x", Metalink: "x", MirrorList: "x", Options: map[string]any{"nil": nil}}}},
			[]string{"yum_repos.a.baseurl", "yum_repos.a.metalink", "yum_repos.a.mirrorlist", "yum_repos.a.nil"}},
		{"yum empty option", Config{YumRepos: YumRepos{"a": {BaseURL: "https://a.example", Options: map[string]any{"": 1}}}},
			[]string{"yum_repos.a", "yum_repos.a"}},
		{"zypper", Config{Zypper: &ZypperConfig{}}, []string{"zypper"}},
		{"zypper uri", Config{Zypper: &ZypperConfig{Repos: []ZypperRepo{{ID: "a", BaseURL: "x"}}}}, []string{"zypper.repos[0].baseurl"}},
		{"commands", Config{BootCmd: []Command{NullCommand(), {}, ExecCommand("", "a")}}, []string{"bootcmd[0]", "bootcmd[1]", "bootcmd[2][0]"}},
		{"empty command argument", Config{RunCmd: []Command{ExecCommand("ssh-keygen", "-N", "")}}, nil},
		{"write_files permissions", Config{WriteFiles: []WriteFile{{Path: "/a", Permissions: "0600"}, {Path: "/b", Permissions: "0o600"}, {Path: "/c", Permissions: "rw-------"}, {Path: "/d", Permissions: "0800"}}},
			[]string{"write_files[2].permissions", "write_files[3].permissions"}},
		{"values cloud-init drops", Config{
			FSSetup: []FilesystemSetup{{Device: "/dev/sda", Filesystem: "ext4", Partition: &StringOrInt{Int: Int(-1)}}},
			LXD:     &LXDConfig{Bridge: &LXDBridge{Mode: LXDBridgeModeNew, IPv4Address: "192.0.2.1", IPv4Netmask: Int(0), IPv6Address: "2001:db8::1", IPv6Netmask: Int(0)}},
		}, []string{"fs_setup[0].partition", "lxd.bridge.ipv4_netmask", "lxd.bridge.ipv6_netmask"}},
		{"ansible galaxy", ansibleWith(func(a *AnsibleConfig) { a.Galaxy = &AnsibleGalaxy{Actions: [][]string{{"ansible-galaxy"}, {}, {""}}} }),
			[]string{"ansible.galaxy.actions[1]", "ansible.galaxy.actions[2][0]"}},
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
		{"mount gaps", Config{Mounts: []MountEntry{
			{Spec: "a", File: "/mnt", Options: "defaults"}, {Spec: "a", VFSType: "ext4", PassNo: "2"}, {Spec: "a"}, {Spec: "a", File: "/mnt", VFSType: "auto"}}},
			[]string{"mounts[0]", "mounts[1]"}},
		{"user expiry", Config{User: &UserEntry{Name: "a", ExpireDate: "2030-01-31"}, Users: []UserEntry{{Name: "a", ExpireDate: "not-a-date"}, {Name: "a", ExpireDate: "2030-02-30"}, {Name: "a", ExpireDate: "0000-01-01"}}},
			[]string{"users[0].expiredate", "users[1].expiredate", "users[2].expiredate"}},
		{"yum repo ids", Config{YumRepos: YumRepos{"mongodb-org-7.0": {BaseURL: "https://a.example"}, "copr:host:group:proj": {BaseURL: "https://a.example"}, "a{b}": {BaseURL: "https://a.example"}, "epel/9": {BaseURL: "https://a.example"}, "a+b": {BaseURL: "https://a.example"}, "a]b": {BaseURL: "https://a.example"}}},
			[]string{"yum_repos.a{b}", "yum_repos.epel/9", "yum_repos.a+b", "yum_repos.a]b"}},
		{"templates in checked formats", Config{
			WriteFiles: []WriteFile{{Path: "/a", Permissions: "{{ v1.p }}"}, {Path: "/a", Permissions: "0644{# x #}"}},
			User:       &UserEntry{Name: "a", ExpireDate: "{{ v1.p }}"},
			SSHPWAuth:  StringValue("{{ v1.p }}"),
			Mounts:     []MountEntry{{Spec: "{% if v1.region == 'us' %}/dev/a{% endif %}", File: "/d"}, {Spec: "{{ {'a': {'b': 1}}[v1.x] }}", File: "/d"}, {Spec: "/dev/a{# a b #}", File: "/d"}, {Spec: "{{ v1.x | replace(' ', '\\040') }}", File: "/d"}},
			YumRepos:   YumRepos{"a": {BaseURL: "https://a.example", Name: "{% if v1.x %}b{% endif %}"}, "b": {BaseURL: "https://a.example", Name: "b 5%"}},
			FSSetup:    []FilesystemSetup{{Device: "a", Cmd: &StringOrStringSlice{String: "mkfs {% if v1.x %}-q{% endif %} %(device)s"}}},
			PhoneHome:  &PhoneHomeConfig{URL: "http://a/{{ {'a':{'b':1}}[v1.x] }}"},
			NTP:        &NTPConfig{"servers": []string{"{{ {'a':{'b':1}}[v1.x] }}"}},
			UbuntuPro: &UbuntuProConfig{Config: &UbuntuProSettings{
				HTTPProxy: StringSetting("{{ v1.proxy }}"), HTTPSProxy: StringSetting("ftp://{{ v1.proxy }}")}},
		}, []string{"yum_repos.b.name", "ubuntu_pro.config.https_proxy"}},
		{"no users", Config{NoUsers: true, Users: []UserEntry{{Name: "a"}}}, []string{"users"}},
		{"no users with user", Config{NoUsers: true, User: &UserEntry{Name: "a"}}, []string{"users"}},
		{"generate_mirrorlists", Config{APT: &APTConfig{GenerateMirrorLists: Bool(true)}}, []string{"apt.generate_mirrorlists"}},
		{"both playbook forms", Config{Ansible: &AnsibleConfig{InstallMethod: AnsibleInstallMethodPip, PackageName: "a",
			Pull: &AnsiblePull{URL: "u", PlaybookName: "a", PlaybookNames: []string{""}}}},
			[]string{"ansible.pull.playbook_name", "ansible.pull.playbook_names[0]"}},
		{"mounts", Config{Mounts: []MountEntry{{}}, MountDefaultFields: &MountDefaults{StringPtr("")}}, []string{"mounts[0]",
			"mount_default_fields[0]", "mount_default_fields[2]", "mount_default_fields[3]", "mount_default_fields[4]", "mount_default_fields[5]"}},
		{"snapuser with default", Config{Users: []UserEntry{{SnapUser: "a@x"}, UserReference("default")}}, []string{"users[0].snapuser"}},
		{"snapuser with user", Config{User: &UserEntry{Name: "a"}, Users: []UserEntry{{SnapUser: "a@x"}}}, []string{"users[0].snapuser"}},
		{"two snapusers", Config{Users: []UserEntry{{Name: "a"}, {SnapUser: "a@x"}, {SnapUser: "b@x"}}}, []string{"users[2].snapuser"}},
		{"partition percentage", Config{DiskSetup: DiskSetupMap{"a": {Layout: &DiskLayout{Parts: []PartitionLayout{{Size: 50}, {Size: 101}}}}}}, []string{"disk_setup.a.layout[1]"}},
		{"binary condition", Config{PowerState: &PowerState{Mode: PowerOff, Condition: ConditionString("\xff")}}, []string{"power_state.condition"}},
		{"binary seed command", Config{RandomSeed: &RandomSeedConfig{Command: []string{"a", "\xff"}}}, []string{"random_seed.command[1]"}},
		{"salt lone key", Config{SaltMinion: &SaltMinionConfig{PublicKey: "a"}}, []string{"salt_minion"}},
		{"accepted variants", Config{
			CACerts: &CACertsConfig{RemoveDefaults: Bool(false)},
			NTP:     &NTPConfig{"servers": []string{"a.example"}, "pools": []string{"{{ v1.region }}.ntp.example"}},
			Users:   []UserEntry{{Name: "a"}, {SnapUser: "a@x"}},
		}, nil},
		{"partition total", Config{DiskSetup: DiskSetupMap{
			"a": {Layout: &DiskLayout{Parts: []PartitionLayout{{Size: 60}, {Size: 60}, {Size: 10}}}},
			"b": {Layout: &DiskLayout{Parts: []PartitionLayout{{Size: 60}, {Size: 60}}}},
		}}, []string{"disk_setup.a.layout"}},
		{"mount whitespace", Config{
			Mounts:             []MountEntry{{Spec: "a", File: "/my\\040data"}, {Spec: "a", File: "/my data"}, {Spec: "/dev/disk/by-label/my\\x20disk", File: "/a"}},
			MountDefaultFields: &MountDefaults{nil, nil, StringPtr("auto"), StringPtr("defaults, nofail"), StringPtr("0"), StringPtr("2")},
		}, []string{"mounts[0]", "mounts[1]", "mount_default_fields[3]"}},
		{"mount templates", Config{
			Mounts:             []MountEntry{{Spec: "{{ ds.meta_data.dev }}", File: "/d"}, {Spec: "x y", File: "/d"}},
			MountDefaultFields: &MountDefaults{nil, nil, StringPtr("{{ v1.fs }}"), StringPtr("defaults"), StringPtr("0"), StringPtr("2")},
			Swap:               &SwapDefinition{Filename: "/{{ v1.x }}", Size: AutoSize()},
		}, []string{"mounts[1]"}},
		{"fs_setup cmd format", Config{FSSetup: []FilesystemSetup{
			{Device: "a", Cmd: &StringOrStringSlice{String: "mkfs.ext4 -m 5%% -L %(label)s %(device)s"}},
			{Device: "a", Cmd: &StringOrStringSlice{String: "mkfs.ext4 -m 5% %(device)s"}},
		}}, []string{"fs_setup[1].cmd"}},
		{"yum repo id collisions", Config{YumRepos: YumRepos{"DEFAULT": {BaseURL: "https://a.example"}, "a b": {BaseURL: "https://a.example"}, "a-b": {BaseURL: "https://a.example"}}},
			[]string{"yum_repos.DEFAULT", "yum_repos.a-b"}},
		{"yum option types", Config{YumRepos: YumRepos{"a": {BaseURL: "https://a.example", Options: map[string]any{
			"gpgcheck": Bool(true), "password": StringPtr("a%b"), "username": SSHKeyType("a%b"), "x": (*bool)(nil)}}}},
			[]string{"yum_repos.a.password", "yum_repos.a.username", "yum_repos.a.x"}},
		{"ntp index after wrong type", Config{NTP: &NTPConfig{"servers": []any{1, "a.example", "a_b"}}}, []string{"ntp.servers[0]"}},
		{"user import id", Config{User: &UserEntry{Name: "a", SSHImportID: []string{"gh:a"}}}, []string{"user.ssh_import_id"}},
		{"default user import id", Config{Users: []UserEntry{{Name: "default", SSHImportID: []string{"gh:a"}}, {Name: "a", SSHImportID: []string{"gh:a"}}}}, []string{"users[0].ssh_import_id"}},
		{"swap filename", Config{Swap: &SwapDefinition{Filename: "/my swap", Size: AutoSize()}}, []string{"swap.filename"}},
		{"password with chpasswd users", Config{Password: "a", ChPasswd: &ChPasswd{Users: []PasswordUser{{Name: "a", Password: "b"}}}}, []string{"password"}},
		{"ssh_pwauth word", Config{SSHPWAuth: StringValue("maybe")}, []string{"ssh_pwauth"}},
		{"ssh_pwauth unchanged", Config{SSHPWAuth: StringValue("Unchanged")}, nil},
		{"table type without layout", Config{DiskSetup: DiskSetupMap{"a": {TableType: "bad"}}}, []string{"disk_setup.a.table_type", "disk_setup.a.layout"}},
		{"untyped pointers", Config{
			NTP: &NTPConfig{"enabled": Bool(true), "ntp_client": StringPtr("chrony"), "servers": []*string{StringPtr("a.example")}},
			APT: &APTConfig{Primary: []APTMirrorConfig{{"arches": []string{"default"}, "uri": StringPtr("https://a.example"), "search_dns": Bool(true)}}},
		}, nil},
		{"invalid utf-8", Config{
			Hostname:   "\xff",
			Groups:     []GroupEntry{Group("a\xff", "b")},
			Packages:   []PackageEntry{APTPackages(PackageSpec{Name: "\xff"})},
			RandomSeed: &RandomSeedConfig{Data: "\xff"},
			NTP:        &NTPConfig{"config": map[string]any{"template": "\xff"}},
			Puppet:     &PuppetConfig{CSRAttributes: &PuppetCSRAttributes{CustomAttributes: RawObject{"a": "\xff"}}},
			Zypper:     &ZypperConfig{Config: map[string]any{"\xff": "a", "b": yaml.Node{Kind: yaml.ScalarNode, Value: "\xff"}}},
		}, []string{"hostname", "groups[0]", "packages[0].apt[0]", "ntp.config.template", "zypper.config"}},
		{"ntp list types", Config{NTP: &NTPConfig{"servers": []int{1}, "pools": []any{"a.example", nil, 1}}}, []string{"ntp.pools[1]", "ntp.pools[2]", "ntp.servers[0]"}},
		{"swap", Config{Swap: &SwapDefinition{Size: &SizeOrValue{}, MaxSize: AutoSize()}}, []string{"swap.size", "swap.maxsize"}},
		{"swap values", Config{Swap: &SwapDefinition{Size: HumanSize("1 GB"), MaxSize: BytesSize(-1)}}, []string{"swap.size", "swap.maxsize"}},
		{"disks", Config{DeviceAliases: map[string]string{"a": ""}, DiskSetup: DiskSetupMap{"b": {}, "c": {TableType: "bad", Layout: RemoveLayout()}}},
			[]string{"device_aliases.a", "disk_setup.b.layout", "disk_setup.c.table_type"}},
		{"filesystem forms cloud-init cannot run", Config{FSSetup: []FilesystemSetup{
			{Device: "/dev/sda1", Filesystem: "ext4", ExtraOpts: &StringOrStringSlice{String: "-E x"}, Cmd: &StringOrStringSlice{List: []string{"mkfs"}}}}},
			[]string{"fs_setup[0].extra_opts", "fs_setup[0].cmd"}},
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
			Remotes: map[string]string{"comment": "# only", "words": "a b c", "port": "host:bad",
				"comments": "192.0.2.1 # x # y", "bracket": "[a", "proto": "@[a", "trailing": "10.0.0.1:514 ", "leading": " @10.0.0.1", "tab": "10.0.0.1:514\t# x"}}},
			[]string{"rsyslog.service_reload_command", "rsyslog.configs[0].content", "rsyslog.remotes.comments", "rsyslog.remotes.bracket", "rsyslog.remotes.proto", "rsyslog.remotes.trailing", "rsyslog.remotes.leading", "rsyslog.remotes.tab", "rsyslog.remotes.comment", "rsyslog.remotes.words", "rsyslog.remotes.port"}},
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
