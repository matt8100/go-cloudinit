package cloudinit

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

func validatePhoneHome(errs *ValidationErrors, config *PhoneHomeConfig) {
	if config == nil {
		return
	}
	if config.URL == "" {
		errs.add("phone_home.url", "url is required")
	} else if !validateURI(config.URL) {
		errs.add("phone_home.url", "must be an absolute URI")
	}
	if config.Tries != nil && *config.Tries < 0 {
		errs.add("phone_home.tries", "must be >= 0")
	}
	if config.Post == nil {
		return
	}
	validateEither(errs, "phone_home.post", config.Post.All, len(config.Post.Fields) > 0,
		"must define All or at least one field", "cannot set All and Fields together")
	for i, field := range config.Post.Fields {
		switch field {
		case PhoneHomePubKeyRSA, PhoneHomePubKeyECDSA, PhoneHomePubKeyED25519, PhoneHomeInstanceID, PhoneHomeHostname, PhoneHomeFQDN:
		default:
			errs.add(formatIndex("phone_home.post", i), fmt.Sprintf("unsupported phone_home field %q", field))
		}
	}
}

func validatePowerState(errs *ValidationErrors, power *PowerState) {
	if power == nil {
		return
	}
	switch power.Mode {
	case PowerOff, Reboot, Halt:
	case "":
		errs.add("power_state.mode", "mode is required")
	default:
		errs.add("power_state.mode", "must be one of poweroff, reboot, halt")
	}
	if power.Delay != nil {
		validateEither(errs, "power_state.delay", power.Delay.Now, power.Delay.Minutes != nil,
			"must define now or minutes", "cannot define both now and minutes")
		if power.Delay.Minutes != nil && *power.Delay.Minutes < 0 {
			errs.add("power_state.delay", "minutes must be >= 0")
		}
	}
	if power.Timeout != nil && *power.Timeout < 0 {
		errs.add("power_state.timeout", "must be >= 0")
	}
	if condition := power.Condition; condition != nil {
		if countTrue(condition.Bool != nil, condition.Command != nil, condition.String != "") != 1 {
			errs.add("power_state.condition", "must define exactly one of Bool, Command, or String")
		}
		if condition.Command != nil {
			validateCommand(errs, "power_state.condition", *condition.Command, false)
		}
	}
}

func validateGrowPart(errs *ValidationErrors, config *GrowPartConfig) {
	if config == nil {
		return
	}
	switch config.Mode {
	case "", GrowPartAuto, GrowPartGrowPart, GrowPartGPart, GrowPartOff:
	default:
		errs.add("growpart.mode", "unsupported mode")
	}
	validateNonEmptyStrings(errs, "growpart.devices", config.Devices, "devices must be non-empty")
}

func validateResizeRootFS(errs *ValidationErrors, value *ResizeRootFSValue) {
	if value == nil {
		return
	}
	validateEither(errs, "resize_rootfs", value.Enabled != nil, value.Mode != "",
		"must define Enabled or Mode", "cannot define both Enabled and Mode")
	if value.Mode != "" && value.Mode != ResizeRootFSNoBlock {
		errs.add("resize_rootfs", fmt.Sprintf("unsupported mode %q", value.Mode))
	}
}

func validateSystemModules(errs *ValidationErrors, cfg Config) {
	switch cfg.ByobuByDefault {
	case "", "enable-system", "enable-user", "disable-system", "disable-user", "enable", "disable", "user", "system":
	default:
		errs.add("byobu_by_default", fmt.Sprintf("unsupported byobu mode %q", cfg.ByobuByDefault))
	}
	if cfg.Fan != nil && cfg.Fan.Config == "" {
		errs.add("fan.config", "config is required")
	}
	if cfg.GrubDpkg != nil && cfg.GrubDpkg.GrubPCInstallDevicesEmpty != nil {
		value := cfg.GrubDpkg.GrubPCInstallDevicesEmpty
		validateEither(errs, "grub_dpkg.grub-pc/install_devices_empty", value.Bool != nil, value.String != "",
			"must define either Bool or String", "must define exactly one of Bool or String")
	}
	if cfg.Updates != nil && cfg.Updates.Network != nil {
		if len(cfg.Updates.Network.When) == 0 {
			errs.add("updates.network.when", "when is required")
		}
		for i, when := range cfg.Updates.Network.When {
			switch when {
			case "boot-new-instance", "boot-legacy", "boot", "hotplug":
			default:
				errs.add(formatIndex("updates.network.when", i), fmt.Sprintf("unsupported value %q", when))
			}
		}
	}
	if cfg.Keyboard != nil && cfg.Keyboard.Layout == "" {
		errs.add("keyboard.layout", "layout is required")
	}
	if cfg.ResolvConf != nil && !valueTrue(cfg.ManageResolvConf) {
		errs.add("manage_resolv_conf", "must be true when resolv_conf is provided")
	}
	validateRandomSeed(errs, cfg.RandomSeed)
	if cfg.Drivers != nil && cfg.Drivers.Nvidia != nil && cfg.Drivers.Nvidia.LicenseAccepted == nil {
		errs.add("drivers.nvidia.license-accepted", "license-accepted is required")
	}
	if cfg.Autoinstall != nil {
		if cfg.Autoinstall.Version == 0 {
			errs.add("autoinstall.version", "version is required")
		}
		validateInlineMapKeys(errs, "autoinstall", cfg.Autoinstall.Extra, *cfg.Autoinstall)
	}
	validateNTP(errs, cfg.NTP)
	validateWireGuard(errs, cfg.WireGuard)
}

func validateRandomSeed(errs *ValidationErrors, config *RandomSeedConfig) {
	if config == nil {
		return
	}
	switch config.Encoding {
	case "", "raw", "base64", "b64", "gzip", "gz":
	default:
		errs.add("random_seed.encoding", "unsupported encoding")
	}
	if len(config.Command) > 0 || valueTrue(config.CommandRequired) {
		validateExecutable(errs, "random_seed.command", config.Command)
	}
}

func validateWireGuard(errs *ValidationErrors, config *WireGuardConfig) {
	if config == nil {
		return
	}
	if len(config.Interfaces) == 0 {
		errs.add("wireguard.interfaces", "at least one interface is required")
	}
	for i, iface := range config.Interfaces {
		path := formatIndex("wireguard.interfaces", i)
		validateRequired(errs, path, "name", iface.Name)
		validateRequired(errs, path, "config_path", iface.ConfigPath)
		validateRequired(errs, path, "content", iface.Content)
	}
	validateUniqueStrings(errs, "wireguard.readinessprobe", config.ReadinessProbe)
}

// ntpHostnamePattern matches dot-separated labels of 1 to 63 characters, with an optional trailing dot.
var ntpHostnamePattern = regexp.MustCompile(`^(?:[0-9A-Za-z](?:[0-9A-Za-z-]{0,61}[0-9A-Za-z])?(?:\.|$))+$`)

func validNTPHostname(value string) bool {
	value = jinjaPattern.ReplaceAllLiteralString(value, "x")
	return net.ParseIP(value) != nil ||
		len(strings.TrimSuffix(value, ".")) <= 253 && ntpHostnamePattern.MatchString(value)
}

func validateNTP(errs *ValidationErrors, cfg *NTPConfig) {
	if cfg == nil {
		return
	}
	for _, key := range sortedKeys(*cfg) {
		value := plainScalar((*cfg)[key])
		switch key {
		case "pools", "servers", "peers":
			items := validateStringListValue(errs, "ntp."+key, value, 0)
			validateUniqueStrings(errs, "ntp."+key, items)
			for i, item := range items {
				if item != "" && !validNTPHostname(item) {
					errs.add(formatIndex("ntp."+key, i), "must be a valid hostname")
				}
			}
		case "allow":
			items := validateStringListValue(errs, "ntp.allow", value, 0)
			validateUniqueStrings(errs, "ntp.allow", items)
		case "ntp_client":
			client, ok := value.(string)
			if !ok {
				errs.add("ntp.ntp_client", "must be a string")
				continue
			}
			switch client {
			case "", "auto", "chrony", "ntp", "ntpdate", "openntpd", "systemd-timesyncd":
			default:
				config, _ := asStringKeyMap((*cfg)["config"])
				for _, required := range []string{"check_exe", "confpath", "packages", "service_name", "template"} {
					if value, ok := config[required]; !ok || plainScalar(value) == "" {
						errs.add("ntp.ntp_client", fmt.Sprintf("client %q is not built in and requires a non-empty config.%s", client, required))
						break
					}
				}
			}
		case "enabled":
			if _, ok := value.(bool); !ok {
				errs.add("ntp.enabled", "must be a boolean")
			}
		case "config":
			validateNTPClientConfig(errs, "ntp.config", value)
		default:
			errs.add("ntp."+key, "unsupported property")
		}
	}
}

func validateNTPClientConfig(errs *ValidationErrors, path string, value any) {
	config, ok := asStringKeyMap(value)
	if !ok {
		errs.add(path, "must be an object")
		return
	}
	if len(config) == 0 {
		errs.add(path, "must define at least one property")
		return
	}
	for _, key := range sortedKeys(config) {
		item := plainScalar(config[key])
		switch key {
		case "confpath", "check_exe", "service_name", "template":
			if text, ok := item.(string); !ok {
				errs.add(path+"."+key, "must be a string")
			} else if key == "confpath" && text == "" {
				errs.add(path+"."+key, "must be non-empty")
			}
		case "packages":
			items := validateStringListValue(errs, path+".packages", item, 0)
			validateUniqueStrings(errs, path+".packages", items)
		default:
			errs.add(path+"."+key, "unsupported property")
		}
	}
}
