package cloudinit

import (
	"fmt"
	"regexp"
	"strings"
)

var rsyslogCommentPattern = regexp.MustCompile(` *#+ *`)
var rsyslogRemotePattern = regexp.MustCompile(`^(@{0,2})(?:\[([^\]]*)\]|([^:\[\s]*))(?::([0-9]+))?$`)
var landscapeTagsPattern = regexp.MustCompile(`^[-_0-9a-zA-Z]+(,[-_0-9a-zA-Z]+)*$`)

func validateIntegrationModules(errs *ValidationErrors, cfg Config) {
	validateAnsible(errs, cfg.Ansible)
	validateChef(errs, cfg.Chef)
	validateLandscape(errs, cfg.Landscape)
	validateLXD(errs, cfg.LXD)
	if cfg.MCollective != nil && cfg.MCollective.Conf != nil {
		validateInlineMapKeys(errs, "mcollective.conf", cfg.MCollective.Conf.Extra, *cfg.MCollective.Conf)
		validateScalarMapValues(errs, "mcollective.conf", cfg.MCollective.Conf.Extra)
	}
	validatePuppet(errs, cfg.Puppet)
	validateRHSubscription(errs, cfg.RHSubscription)
	validateRsyslog(errs, cfg.Rsyslog)
	if salt := cfg.SaltMinion; salt != nil && (salt.PublicKey == "") != (salt.PrivateKey == "") {
		errs.add("salt_minion", "public_key and private_key must be provided together")
	}
	if cfg.UbuntuPro != nil && cfg.UbuntuPro.Config != nil {
		validateInlineMapKeys(errs, "ubuntu_pro.config", cfg.UbuntuPro.Config.Extra, *cfg.UbuntuPro.Config)
		validateNullableHTTPURI(errs, "ubuntu_pro.config.http_proxy", cfg.UbuntuPro.Config.HTTPProxy)
		validateNullableHTTPURI(errs, "ubuntu_pro.config.https_proxy", cfg.UbuntuPro.Config.HTTPSProxy)
		validateNullableHTTPURI(errs, "ubuntu_pro.config.global_apt_http_proxy", cfg.UbuntuPro.Config.GlobalAPTHTTPProxy)
		validateNullableHTTPURI(errs, "ubuntu_pro.config.global_apt_https_proxy", cfg.UbuntuPro.Config.GlobalAPTHTTPSProxy)
		validateNullableHTTPURI(errs, "ubuntu_pro.config.ua_apt_http_proxy", cfg.UbuntuPro.Config.UAAPTHTTPProxy)
		validateNullableHTTPURI(errs, "ubuntu_pro.config.ua_apt_https_proxy", cfg.UbuntuPro.Config.UAAPTHTTPSProxy)
	}
}

func validateAnsible(errs *ValidationErrors, config *AnsibleConfig) {
	if config == nil {
		return
	}
	switch config.InstallMethod {
	case AnsibleInstallMethodDistro, AnsibleInstallMethodPip:
	case "":
		errs.add("ansible.install_method", "install_method is required")
	default:
		errs.add("ansible.install_method", fmt.Sprintf("unsupported install_method %q", config.InstallMethod))
	}
	validateRequired(errs, "ansible", "package_name", config.PackageName)
	if config.Pull != nil {
		validateRequired(errs, "ansible.pull", "url", config.Pull.URL)
		validateEither(errs, "ansible.pull.playbook_name", config.Pull.PlaybookName != "", len(config.Pull.PlaybookNames) > 0,
			"playbook_name or playbook_names is required", "cannot be combined with playbook_names")
		validateNonEmptyStrings(errs, "ansible.pull.playbook_names", config.Pull.PlaybookNames, "playbook names must be non-empty")
	}
	if config.Galaxy != nil {
		if len(config.Galaxy.Actions) == 0 {
			errs.add("ansible.galaxy.actions", "actions is required")
		}
		for i, action := range config.Galaxy.Actions {
			validateExecutable(errs, formatIndex("ansible.galaxy.actions", i), action)
		}
	}
	if config.SetupController != nil {
		if len(config.SetupController.Repositories) == 0 && len(config.SetupController.RunAnsible) == 0 {
			errs.add("ansible.setup_controller", "repositories or run_ansible is required")
		}
		for i, repo := range config.SetupController.Repositories {
			path := formatIndex("ansible.setup_controller.repositories", i)
			validateRequired(errs, path, "path", repo.Path)
			validateRequired(errs, path, "source", repo.Source)
		}
		for i, run := range config.SetupController.RunAnsible {
			path := formatIndex("ansible.setup_controller.run_ansible", i)
			validateInlineMapKeys(errs, path, run.Extra, run)
			validateRequired(errs, path, "playbook_dir", run.PlaybookDir)
			validateRequired(errs, path, "playbook_name", run.PlaybookName)
			if run.Timeout != nil && *run.Timeout < 0 {
				errs.add(path+".timeout", "timeout must be greater than or equal to 0")
			}
			if run.Background != nil && *run.Background < 0 {
				errs.add(path+".background", "background must be greater than or equal to 0")
			}
			if run.Poll != nil && *run.Poll < 0 {
				errs.add(path+".poll", "poll must be greater than or equal to 0")
			}
			if run.Forks != nil && *run.Forks < 0 {
				errs.add(path+".forks", "forks must be greater than or equal to 0")
			}
		}
	}
}

func validateChef(errs *ValidationErrors, config *ChefConfig) {
	if config == nil {
		return
	}
	if isEmptyStruct(*config) {
		errs.add("chef", "must define at least one property")
	}
	validateRequired(errs, "chef", "server_url", config.ServerURL)
	validateRequired(errs, "chef", "validation_name", config.ValidationName)
	switch config.InstallType {
	case "", ChefInstallTypePackages, ChefInstallTypeGems, ChefInstallTypeOmnibus:
	default:
		errs.add("chef.install_type", fmt.Sprintf("unsupported install_type %q", config.InstallType))
	}
	switch config.ChefLicense {
	case "", ChefLicenseAccept, ChefLicenseAcceptSilent, ChefLicenseAcceptNoPersist:
	default:
		errs.add("chef.chef_license", fmt.Sprintf("unsupported chef_license %q", config.ChefLicense))
	}
	validateUniqueStrings(errs, "chef.directories", config.Directories)
}

func validateLandscape(errs *ValidationErrors, config *LandscapeConfig) {
	if config == nil {
		return
	}
	if config.Client == nil {
		errs.add("landscape.client", "client is required")
	} else {
		validateInlineMapKeys(errs, "landscape.client", config.Client.Extra, *config.Client)
		validateRequired(errs, "landscape.client", "account_name", config.Client.AccountName)
		validateRequired(errs, "landscape.client", "computer_title", config.Client.ComputerTitle)
		switch config.Client.LogLevel {
		case "", "debug", "info", "warning", "error", "critical":
		default:
			errs.add("landscape.client.log_level", fmt.Sprintf("unsupported log_level %q", config.Client.LogLevel))
		}
		if config.Client.Tags != "" && !landscapeTagsPattern.MatchString(config.Client.Tags) {
			errs.add("landscape.client.tags", "tags must be a comma-separated list of letters, digits, hyphens, or underscores")
		}
	}
}

func validateLXD(errs *ValidationErrors, config *LXDConfig) {
	if config == nil {
		return
	}
	if *config == (LXDConfig{}) {
		errs.add("lxd", "must define init, bridge, or preseed")
	}
	if config.Preseed != "" && (config.Init != nil || config.Bridge != nil) {
		errs.add("lxd", "preseed cannot be combined with init or bridge")
	}
	if config.Init != nil {
		switch config.Init.StorageBackend {
		case "", LXDStorageBackendZFS, LXDStorageBackendDir, LXDStorageBackendLVM, LXDStorageBackendBTRFS:
		default:
			errs.add("lxd.init.storage_backend", fmt.Sprintf("unsupported storage_backend %q", config.Init.StorageBackend))
		}
	}
	if config.Bridge != nil {
		switch config.Bridge.Mode {
		case LXDBridgeModeNone, LXDBridgeModeExisting, LXDBridgeModeNew:
		case "":
			errs.add("lxd.bridge.mode", "mode is required")
		default:
			errs.add("lxd.bridge.mode", fmt.Sprintf("unsupported mode %q", config.Bridge.Mode))
		}
		if config.Bridge.MTU != nil && *config.Bridge.MTU < -1 {
			errs.add("lxd.bridge.mtu", "mtu must be greater than or equal to -1")
		}
		if config.Bridge.IPv4Address != "" && (config.Bridge.IPv4Netmask == nil || *config.Bridge.IPv4Netmask <= 0) {
			errs.add("lxd.bridge.ipv4_netmask", "a positive ipv4_netmask is required when ipv4_address is set")
		}
		if config.Bridge.IPv6Address != "" && (config.Bridge.IPv6Netmask == nil || *config.Bridge.IPv6Netmask <= 0) {
			errs.add("lxd.bridge.ipv6_netmask", "a positive ipv6_netmask is required when ipv6_address is set")
		}
	}
}

func validatePuppet(errs *ValidationErrors, config *PuppetConfig) {
	if config == nil {
		return
	}
	switch config.InstallType {
	case "", PuppetInstallTypePackages, PuppetInstallTypeAIO:
	default:
		errs.add("puppet.install_type", fmt.Sprintf("unsupported install_type %q", config.InstallType))
	}
}

func validateRHSubscription(errs *ValidationErrors, config *RHSubscriptionConfig) {
	if config == nil {
		return
	}
	hasUserPass := config.Username != "" || config.Password != ""
	hasActivation := config.ActivationKey != "" || config.Org != ""
	if hasUserPass && hasActivation {
		errs.add("rh_subscription", "username/password cannot be combined with activation-key/org")
	}
	if (config.Username == "") != (config.Password == "") {
		errs.add("rh_subscription", "username and password must be provided together")
	}
	if (config.ActivationKey == "") != (config.Org == "") {
		errs.add("rh_subscription", "activation-key and org must be provided together")
	}
	if config.ServiceLevel != "" && !valueTrue(config.AutoAttach) {
		errs.add("rh_subscription.service-level", "service-level requires auto-attach to be true")
	}
}

func validateRsyslog(errs *ValidationErrors, config *RsyslogConfig) {
	if config == nil {
		return
	}
	if reload := config.ServiceReloadCommand; validateStringOrStringSlice(errs, "rsyslog.service_reload_command", reload) &&
		reload.String != "" && reload.String != "auto" {
		errs.add("rsyslog.service_reload_command", "string value must be auto")
	}
	for i, entry := range config.Configs {
		if entry.Content == "" {
			errs.add(formatIndex("rsyslog.configs", i)+".content", "content is required")
		}
	}
	for _, name := range sortedKeys(config.Remotes) {
		remote := config.Remotes[name]
		if remote == "" {
			continue // cloud-init skips empty remotes
		}
		if err := validateRsyslogRemote(remote); err != nil {
			errs.add("rsyslog.remotes."+name, err.Error())
		}
	}
	validateUniqueStrings(errs, "rsyslog.packages", config.Packages)
}

func validateRsyslogRemote(line string) error {
	parts := rsyslogCommentPattern.Split(line, -1)
	if len(parts) > 2 {
		return fmt.Errorf("must contain at most one comment")
	}
	tokens := strings.Fields(parts[0])
	if len(tokens) != 1 && len(tokens) != 2 {
		return fmt.Errorf("invalid remote target")
	}
	target := parts[0]
	if len(tokens) == 2 {
		target = tokens[1] // the first token is the filter
	}
	match := rsyslogRemotePattern.FindStringSubmatch(target)
	if match == nil {
		return fmt.Errorf("invalid remote target")
	}
	if match[2] == "" && match[3] == "" {
		return fmt.Errorf("address is required")
	}
	return nil
}

func validateNullableHTTPURI(errs *ValidationErrors, path string, value *NullableString) {
	if value == nil || value.String == nil {
		return
	}
	if value.Null {
		errs.add(path, "must define either String or Null")
		return
	}
	if !validateURI(*value.String) {
		errs.add(path, "must be an absolute URI")
		return
	}
	if scheme, _, _ := strings.Cut(strings.ToLower(*value.String), ":"); scheme != "http" && scheme != "https" && !hasTemplate(scheme) {
		errs.add(path, "must use http or https")
	}
}
