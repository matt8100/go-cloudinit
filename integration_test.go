package cloudinit

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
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

// TestCloudInitSchemaAcceptsEveryField checks every typed key against
// cloud-init, and fails when a new field is not part of the fixtures.
func TestCloudInitSchemaAcceptsEveryField(t *testing.T) {
	newer := newerCloudInitFixture()
	covered := map[string]bool{
		// Kept for compatibility; validation rejects it.
		"APTConfig.GenerateMirrorLists": true,
	}
	fixtures := everyFieldFixtures()
	for _, cfg := range append(fixtures, newer) {
		markSetFields(covered, reflect.ValueOf(cfg))
	}
	for _, name := range structFields(reflect.TypeFor[Config](), map[reflect.Type]bool{}) {
		if !covered[name] {
			t.Errorf("%s is not set in any fixture", name)
		}
	}

	if _, err := exec.LookPath("cloud-init"); err != nil {
		t.Skip("cloud-init binary not available")
	}
	for i, cfg := range fixtures {
		t.Run(strconv.Itoa(i), func(t *testing.T) { checkSchema(t, cfg) })
	}
	t.Run("newer", func(t *testing.T) {
		output, err := exec.Command("cloud-init", "--version").CombinedOutput()
		if err != nil {
			t.Fatalf("cloud-init --version failed: %v\n%s", err, output)
		}
		match := regexp.MustCompile(`\b(\d+)\.(\d+)`).FindSubmatch(output)
		if match == nil {
			t.Fatalf("cannot parse cloud-init version from %q", output)
		}
		major, _ := strconv.Atoi(string(match[1]))
		if major < 26 {
			t.Skipf("cloud-init %s may predate these keys", match[0])
		}
		checkSchema(t, newer)
	})
}

// newerCloudInitFixture sets the keys that older cloud-init schemas reject.
func newerCloudInitFixture() Config {
	return Config{
		Ansible: &AnsibleConfig{
			InstallMethod: AnsibleInstallMethodPip,
			PackageName:   "ansible",
			Pull:          &AnsiblePull{URL: "https://git.example.com/a", PlaybookNames: []string{"a.yml", "b.yml"}},
		},
		RHSubscription: &RHSubscriptionConfig{ActivationKey: "key", Org: "org", ReleaseVersion: "9.4"},
	}
}

func everyFieldFixtures() []Config {
	yes, one, uri := Bool(true), Int(1), StringSetting("http://proxy.example.com:3128")
	raw := RawObject{"key": "value"}
	return []Config{
		{
			PreserveHostname: yes, Hostname: "a", FQDN: "a.example.com", PreferFQDNOverHostname: yes,
			CreateHostnameFile: yes, ManageEtcHosts: ManageEtcHostsEnabled(), Locale: Locale("C.UTF-8"),
			LocaleConfigFile: "/etc/locale", Timezone: "UTC",
			PackageUpdate: yes, PackageUpgrade: yes, PackageRebootIfRequired: yes,
			Packages: []PackageEntry{
				Package("a"), VersionedPackage("b", "1.0"),
				APTPackages(PackageSpec{Name: "c", Version: "2"}), SnapPackages(PackageSpec{Name: "d"}),
			},
			APT: &APTConfig{
				PreserveSourcesList: yes, DisableSuites: []string{"updates"},
				Primary: []APTMirrorConfig{{
					"arches": []string{"default"}, "uri": "http://a.example.com", "search": []string{"http://b.example.com"},
					"search_dns": true, "keyid": "a", "key": "b", "keyserver": "c",
				}},
				Security:        []APTMirrorConfig{{"arches": []string{"amd64"}}},
				AddAPTRepoMatch: ".*", DebconfSelections: map[string]string{"a": "b c d e"},
				SourcesList: "deb a", Conf: "APT {}", HTTPSProxy: "a", HTTPProxy: "b", Proxy: "c", FTPProxy: "d",
				Sources: map[string]APTSource{"a": {
					Source: "deb a", KeyID: "a", Key: "b", KeyServer: "c", Filename: "d", Append: yes,
				}},
			},
			APKRepos: &APKReposConfig{
				PreserveRepositories: yes, LocalRepoBaseURL: "https://a.example.com",
				AlpineRepo: &AlpineRepo{BaseURL: "https://b.example.com", CommunityEnabled: yes, TestingEnabled: yes, Version: "v3.20"},
			},
			APTPipelining: IntValue(1),
			Snap: &SnapConfig{
				Assertions: &StringCollection{Map: map[string]string{"00": "a"}},
				Commands:   &CommandCollection{Map: CommandMap{"00": ExecCommand("snap", "install", "a")}},
			},
			YumRepoDir: "/etc/yum.repos.d",
			YumRepos: YumRepos{"docker-ce.stable": {
				BaseURL: "http://a.example.com", Metalink: "http://b.example.com", MirrorList: "http://c.example.com",
				Name: "a", Enabled: yes, Options: map[string]any{"gpgcheck": true, "priority": 1},
			}},
			Zypper: &ZypperConfig{
				Repos:  []ZypperRepo{{ID: "a", BaseURL: "http://a.example.com", Options: map[string]any{"name": "a"}}},
				Config: raw,
			},
			BootCmd: []Command{ExecCommand("echo", "")},
			RunCmd:  []Command{NullCommand(), ShellCommand("a"), ExecCommand("echo", "")},
			WriteFiles: []WriteFile{{
				Path: "/a", Content: "YQ==", Owner: "root:root", Permissions: "0644", Encoding: "b64", Append: yes, Defer: yes,
				Source: &WriteFileSource{URI: "https://a.example.com", Headers: map[string]string{"a": "b"}},
			}},
			Groups: []GroupEntry{Group("a"), Group("b", "c")},
			User:   &UserEntry{Name: "a"},
			Users: []UserEntry{UserReference("default"), {
				Name: "b", Doas: []string{"permit nopass b"}, ExpireDate: "2030-01-02", GECOS: "B", Groups: []string{"a"},
				HomeDir: "/b", Inactive: "5", LockPasswd: yes, NoCreateHome: Bool(false), NoLogInit: yes, NoUserGroup: yes,
				Passwd: "a", HashedPasswd: "b", PlainTextPasswd: "c", CreateGroups: yes, PrimaryGroup: "b",
				SELinuxUser: "b", Shell: "/bin/sh", SSHAuthorizedKeys: []string{"ssh-rsa a"}, SSHImportID: []string{"gh:b"},
				SSHRedirectUser: Bool(false), System: Bool(false), Sudo: []string{"ALL=(ALL) ALL"}, UID: Int(1000),
			}},
			ChPasswd: &ChPasswd{Expire: yes, Users: []PasswordUser{
				{Name: "a", Type: PasswordTypeText, Password: "a"}, {Name: "b", Password: "b"}, {Name: "c", Type: PasswordTypeRandom},
			}},
			SSHPWAuth: BoolValue(true), SSHAuthorizedKeys: []string{"ssh-rsa a"}, SSHImportID: []string{"gh:a"},
			SSHKeys: &SSHKeys{
				ECDSAPrivate: "a", ECDSAPublic: "b", ECDSACertificate: "c",
				ED25519Private: "a", ED25519Public: "b", ED25519Certificate: "c",
				RSAPrivate: "a", RSAPublic: "b", RSACertificate: "c",
			},
			SSHDeleteKeys: yes, SSHGenKeyTypes: []SSHKeyType{SSHKeyECDSA, SSHKeyED25519, SSHKeyRSA},
			DisableRoot: yes, DisableRootOpts: StringPtr(""), AllowPublicSSHKeys: yes, SSHQuietKeygen: yes,
			SSHPublishHostKeys: &SSHPublishHostKeys{Enabled: yes, Blacklist: []string{"rsa"}},
			NoSSHFingerprints:  yes, AuthKeyHash: "sha512", SSHConsole: &SSHConsoleConfig{EmitKeysToConsole: yes},
			SSHKeyConsoleBlacklist: []string{"a"}, SSHFPConsoleBlacklist: []string{"b"},
			CACerts: &CACertsConfig{RemoveDefaults: yes, Trusted: []string{"a"}}, FinalMessage: "done",
			Mounts:             []MountEntry{{Spec: "sdb", File: "/b", VFSType: "ext4", Options: "noatime", Freq: "0", PassNo: "2"}},
			MountDefaultFields: &MountDefaults{2: StringPtr("auto"), 3: StringPtr("defaults"), 4: StringPtr("0"), 5: StringPtr("2")},
			Swap:               &SwapDefinition{Filename: "/swap", Size: AutoSize(), MaxSize: HumanSize("1.5G")},
			DeviceAliases:      map[string]string{"a": "/dev/sdb"},
			DiskSetup: DiskSetupMap{
				"a": {TableType: "gpt", Overwrite: yes, Layout: &DiskLayout{Parts: []PartitionLayout{{Size: 50}, {Size: 50, Type: "82"}}}},
				"b": {Layout: RemoveLayout()}, "c": {Layout: SimpleLayout(true)},
			},
			FSSetup: []FilesystemSetup{{
				Label: "a", Filesystem: "ext4", Device: "a.1", Partition: &StringOrInt{String: "auto"}, Overwrite: yes,
				ReplaceFS: "ntfs", ExtraOpts: &StringOrStringSlice{List: []string{"-a"}}, Cmd: &StringOrStringSlice{String: "mkfs"},
			}},
			Extra: RawObject{"vendor_data": map[string]any{"enabled": false}},
		},
		{
			PhoneHome: &PhoneHomeConfig{URL: "http://a.example.com", Post: PhoneHomeAllFields(), Tries: one},
			PowerState: &PowerState{
				Delay: DelayMinutes(1), Mode: PowerOff, Message: "bye", Timeout: one, Condition: ConditionCommand(ExecCommand("test", "-f")),
			},
			GrowPart:     &GrowPartConfig{Mode: GrowPartOff, Devices: []string{"/"}, IgnoreGrowrootDisabled: yes},
			ResizeRootFS: ResizeRootFSBackground(), ByobuByDefault: "enable", DisableEC2Metadata: yes,
			Fan: &FanConfig{Config: "a", ConfigPath: "/b"},
			GrubDpkg: &GrubDpkgConfig{
				Enabled: yes, GrubPCInstallDevices: "/dev/sda", GrubEFIInstallDevices: "/dev/sda",
				GrubPCInstallDevicesEmpty: &BoolOrStringDeprecated{Bool: yes},
			},
			Updates:  &HotplugUpdates{Network: &HotplugNetworkConfig{When: []string{"boot-new-instance", "boot-legacy", "boot", "hotplug"}}},
			Keyboard: &KeyboardConfig{Layout: "us", Model: "pc105", Variant: "a", Options: "b"},
			NTP: &NTPConfig{
				"enabled": true, "servers": []string{"a.example.com"}, "pools": []string{"b.example.com"},
				"peers": []string{"c.example.com"}, "allow": []string{"10.0.0.0/8"}, "ntp_client": "myntp",
				"config": map[string]any{
					"confpath": "/a", "check_exe": "b", "packages": []string{"c"}, "service_name": "d", "template": "e",
				},
			},
			ManageResolvConf: yes,
			ResolvConf: &ResolvConfConfig{
				Nameservers: []string{"1.1.1.1"}, SearchDomains: []string{"a"}, Domain: "b", SortList: []string{"10.0.0.0/8"}, Options: raw,
			},
			RandomSeed:  &RandomSeedConfig{File: "/a", Data: "b", Encoding: "raw", Command: []string{"c", ""}, CommandRequired: yes},
			Drivers:     &UbuntuDriversConfig{Nvidia: &NVIDIADrivers{LicenseAccepted: yes, Version: "535"}},
			Autoinstall: &UbuntuAutoinstallConfig{Version: 1, Extra: raw},
			Ansible: &AnsibleConfig{
				InstallMethod: AnsibleInstallMethodDistro, RunUser: "a", ConfigPath: "/b", PackageName: "ansible-core",
				SetupController: &AnsibleSetupController{
					Repositories: []AnsibleRepository{{Path: "/a", Source: "b"}},
					RunAnsible: []AnsibleRun{{
						PlaybookName: "a", PlaybookDir: "b", BecomePasswordFile: "c", ConnectionPasswordFile: "d", ListHosts: yes,
						SyntaxCheck: yes, Timeout: one, VaultID: "e", VaultPasswordFile: "f", Background: one, Check: yes, Diff: yes,
						ModulePath: "g", Poll: one, Args: "h", ExtraVars: "i", Forks: one, Inventory: "j", SCPExtraArgs: "k",
						SFTPExtraArgs: "l", PrivateKey: "m", Connection: "n", ModuleName: "o", Sleep: "p", Tags: "q", SkipTags: "r",
						Extra: raw,
					}},
				},
				Galaxy: &AnsibleGalaxy{Actions: [][]string{{"ansible-galaxy", "install", "a"}}},
				Pull: &AnsiblePull{
					AcceptHostKey: yes, Clean: yes, Full: yes, Diff: yes, SSHCommonArgs: "a", SCPExtraArgs: "b", SFTPExtraArgs: "c",
					PrivateKey: "d", Checkout: "e", ModulePath: "f", Timeout: "1", URL: "g", Connection: "h", VaultID: "i",
					VaultPasswordFile: "j", VerifyCommit: yes, Inventory: "k", ModuleName: "l", Sleep: "m", Tags: "n", SkipTags: "o",
					PlaybookName: "p",
				},
			},
			Chef: &ChefConfig{
				Directories: []string{"/a"}, ConfigPath: "b", ValidationCert: "c", ValidationKey: "d", FirstbootPath: "e", Exec: yes,
				ClientKey: "f", EncryptedDataBagSecret: "g", Environment: "h", FileBackupPath: "i", FileCachePath: "j",
				JSONAttribs: "k", LogLevel: ":info", LogLocation: "l", NodeName: "m", OmnibusURL: "n", OmnibusURLRetries: one,
				OmnibusVersion: "o", PIDFile: "p", ServerURL: "q", ShowTime: yes, SSLVerifyMode: ":verify_peer", ValidationName: "r",
				ForceInstall: yes, InitialAttributes: raw, InstallType: ChefInstallTypeOmnibus, RunList: []string{"s"},
				ChefLicense: ChefLicenseAccept,
			},
			Landscape: &LandscapeConfig{Client: &LandscapeClient{
				URL: "a", PingURL: "b", DataPath: "c", LogLevel: "debug", ComputerTitle: "d", AccountName: "e",
				RegistrationKey: "f", Tags: "g,h", HTTPProxy: "i", HTTPSProxy: "j", Extra: raw,
			}},
			LXD: &LXDConfig{
				Init: &LXDInit{
					NetworkAddress: "a", NetworkPort: one, StorageBackend: LXDStorageBackendZFS, StorageCreateDevice: "b",
					StorageCreateLoop: one, StoragePool: "c", TrustPassword: "d",
				},
				Bridge: &LXDBridge{
					Mode: LXDBridgeModeNew, Name: "a", MTU: Int(-1), IPv4Address: "10.0.0.1", IPv4Netmask: Int(24),
					IPv4DHCPFirst: "10.0.0.2", IPv4DHCPLast: "10.0.0.9", IPv4DHCPLeases: one, IPv4NAT: yes,
					IPv6Address: "fd00::1", IPv6Netmask: Int(64), IPv6NAT: yes, Domain: "b",
				},
			},
			MCollective: &MCollectiveConfig{Conf: &MCollectiveConf{PublicCert: "a", PrivateCert: "b", Extra: RawObject{"c": 1}}},
			Puppet: &PuppetConfig{
				Install: yes, Version: "7", InstallType: PuppetInstallTypeAIO, Collection: "puppet7", AIOInstallURL: "a", Cleanup: yes,
				ConfFile: "b", SSLDir: "c", CSRAttributesPath: "d", PackageName: "e", Exec: yes, ExecArgs: []string{"-t"}, StartService: yes,
				Conf:          &PuppetConf{Main: raw, Server: raw, Agent: raw, User: raw, CACert: "f"},
				CSRAttributes: &PuppetCSRAttributes{CustomAttributes: raw, ExtensionRequests: raw},
			},
			RHSubscription: &RHSubscriptionConfig{
				Username: "a", Password: "b", AutoAttach: yes, ServiceLevel: "c", AddPool: []string{"d"}, EnableRepo: []string{"e"},
				DisableRepo: []string{"f"}, RHSMBaseURL: "g", ServerHostname: "h",
			},
			Rsyslog: &RsyslogConfig{
				ConfigDir: "/a", ConfigFilename: "b", Configs: []RsyslogConfigEntry{RsyslogContent("c"), RsyslogFile("d", "e")},
				Remotes: map[string]string{"a": "*.* @@[::1]:514"}, ServiceReloadCommand: &StringOrStringSlice{String: "auto"},
				InstallRsyslog: yes, CheckExe: "rsyslogd", Packages: []string{"rsyslog"},
			},
			SaltMinion: &SaltMinionConfig{
				PkgName: "a", ServiceName: "b", ConfigDir: "c", Conf: raw, Grains: raw, PublicKey: "d", PrivateKey: "e", PKIDir: "f",
			},
			Spacewalk: &SpacewalkConfig{Server: "a", Proxy: "b", ActivationKey: "c"},
			UbuntuPro: &UbuntuProConfig{
				Enable: []string{"esm-infra"}, EnableBeta: []string{"a"}, Token: "b", Features: &UbuntuProFeatures{DisableAutoAttach: yes},
				Config: &UbuntuProSettings{
					HTTPProxy: uri, HTTPSProxy: uri, GlobalAPTHTTPProxy: uri, GlobalAPTHTTPSProxy: uri, UAAPTHTTPProxy: uri,
					UAAPTHTTPSProxy: NullSetting(), Extra: raw,
				},
			},
			WireGuard: &WireGuardConfig{
				Interfaces: []WireGuardInterface{{Name: "a", ConfigPath: "/b", Content: "c"}}, ReadinessProbe: []string{"true"},
			},
		},
		{NoUsers: true},
		{Users: []UserEntry{{SnapUser: "a@example.com"}}, Password: "a"},
		{LXD: &LXDConfig{Preseed: "config: {}"}, RHSubscription: &RHSubscriptionConfig{ActivationKey: "a", Org: "b"}},
	}
}

// structFields lists the yaml-tagged fields of typ and every struct below it.
func structFields(typ reflect.Type, seen map[reflect.Type]bool) []string {
	switch typ.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return structFields(typ.Elem(), seen)
	case reflect.Struct:
	default:
		return nil
	}
	if seen[typ] {
		return nil
	}
	seen[typ] = true
	var names []string
	for i := range typ.NumField() {
		field := typ.Field(i)
		if tag := field.Tag.Get("yaml"); tag != "" && tag != "-" {
			names = append(names, typ.Name()+"."+field.Name)
			names = append(names, structFields(field.Type, seen)...)
		}
	}
	return names
}

// markSetFields records the fields that structFields lists and value sets.
func markSetFields(covered map[string]bool, value reflect.Value) {
	switch value.Kind() {
	case reflect.Pointer:
		markSetFields(covered, value.Elem())
	case reflect.Slice, reflect.Array:
		for i := range value.Len() {
			markSetFields(covered, value.Index(i))
		}
	case reflect.Map:
		for _, key := range value.MapKeys() {
			markSetFields(covered, value.MapIndex(key))
		}
	case reflect.Struct:
		for i := range value.NumField() {
			if field := value.Field(i); !field.IsZero() {
				covered[value.Type().Name()+"."+value.Type().Field(i).Name] = true
				markSetFields(covered, field)
			}
		}
	}
}
