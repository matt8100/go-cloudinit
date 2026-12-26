package cloudinit

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

var sizePattern = regexp.MustCompile(`^([0-9]+)?\.?[0-9]+[BKMGT]$`)

// supportedModules keeps validation independent of changes to the exported slice.
var supportedModules = slices.Clone(SupportedModules)

// Validate checks the config for schema and runtime-shape errors.
func (c Config) Validate() error {
	var errs ValidationErrors

	validateManageEtcHosts(&errs, c.ManageEtcHosts)
	validateLocale(&errs, c.Locale)
	validatePackages(&errs, c.Packages)
	validateAPT(&errs, c.APT)
	validateAPKRepos(&errs, c.APKRepos)
	validateAPTPipelining(&errs, c.APTPipelining)
	validateSnapConfig(&errs, c.Snap)
	validateYumRepos(&errs, c.YumRepoDir, c.YumRepos)
	validateZypper(&errs, c.Zypper)
	validateCommands(&errs, "bootcmd", c.BootCmd, false)
	validateCommands(&errs, "runcmd", c.RunCmd, true)
	validateWriteFiles(&errs, c.WriteFiles)
	validateGroups(&errs, c.Groups)
	validateUserEntry(&errs, "user", c.User)
	if c.User != nil && len(c.User.SSHImportID) > 0 {
		errs.add("user.ssh_import_id", "cloud-init ignores it for the default user; use the top-level ssh_import_id")
	}
	for i := range c.Users {
		validateUserEntry(&errs, formatIndex("users", i), &c.Users[i])
		if c.Users[i].Name == "default" && len(c.Users[i].SSHImportID) > 0 {
			errs.add(formatIndex("users", i)+".ssh_import_id", "cloud-init ignores it for the default user; use the top-level ssh_import_id")
		}
	}
	if c.NoUsers && (c.User != nil || len(c.Users) > 0) {
		errs.add("users", "NoUsers cannot be combined with User or Users")
	}
	validateSnapUsers(&errs, c.User, c.Users)
	validateChPasswd(&errs, c.ChPasswd)
	if c.Password != "" && c.ChPasswd != nil && len(c.ChPasswd.Users) > 0 {
		errs.add("password", "cloud-init ignores it when chpasswd.users is set; add the user there")
	}
	validateSSH(&errs, c)
	validateCACerts(&errs, c.CACerts)
	validateMounts(&errs, c.Mounts, c.MountDefaultFields, c.Swap)
	validateDiskSetup(&errs, c.DeviceAliases, c.DiskSetup, c.FSSetup)
	validatePhoneHome(&errs, c.PhoneHome)
	validatePowerState(&errs, c.PowerState)
	validateGrowPart(&errs, c.GrowPart)
	validateResizeRootFS(&errs, c.ResizeRootFS)
	validateSystemModules(&errs, c)
	validateIntegrationModules(&errs, c)
	validateConfigExtra(&errs, c.Extra)
	validateUTF8(&errs, "", reflect.ValueOf(c))

	return errs.Err()
}

func validateConfigExtra(errs *ValidationErrors, extra RawObject) {
	for _, name := range sortedKeys(extra) {
		if name == "" {
			errs.add("extra", "extension names must be non-empty")
		} else if slices.Contains(supportedModules, name) {
			errs.add("extra."+name, "conflicts with a supported module")
		}
	}
}

// validateUTF8 rejects strings that yaml.v3 would write as !!binary, which cloud-init
// reads as bytes and fails on. It skips the two fields that can hold binary data, and
// untyped content, which is rendered as given.
func validateUTF8(errs *ValidationErrors, path string, value reflect.Value) {
	join := func(key string) string {
		if path == "" {
			return key
		}
		return mapKeyPath(path, key)
	}
	switch value.Kind() {
	case reflect.String:
		if !utf8.ValidString(value.String()) {
			errs.add(path, "must be valid UTF-8")
		}
	case reflect.Pointer, reflect.Interface:
		validateUTF8(errs, path, value.Elem())
	case reflect.Slice, reflect.Array:
		for i := range value.Len() {
			validateUTF8(errs, formatIndex(path, i), value.Index(i))
		}
	case reflect.Map:
		if value.Type() == reflect.TypeFor[RawObject]() {
			return
		}
		keys := value.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
		for _, key := range keys {
			validateUTF8(errs, path, key)
			validateUTF8(errs, join(key.String()), value.MapIndex(key))
		}
	case reflect.Struct:
		if value.Type() == reflect.TypeFor[yaml.Node]() {
			return
		}
		for i := range value.NumField() {
			field := value.Type().Field(i)
			key, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
			binary := value.Type() == reflect.TypeFor[WriteFile]() && key == "content" ||
				value.Type() == reflect.TypeFor[RandomSeedConfig]() && key == "data"
			if !field.IsExported() || binary {
				continue
			}
			if key == "-" {
				key = ""
			}
			validateUTF8(errs, join(key), value.Field(i))
		}
	}
}
