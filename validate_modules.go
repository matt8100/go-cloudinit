package cloudinit

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func formatIndex(path string, index int) string {
	return path + "[" + strconv.Itoa(index) + "]"
}

func mapKeyPath(path, key string) string {
	if key == "" {
		return path
	}
	return path + "." + key
}

// yumRepoIDPattern is stricter than the schema, whose " -_" is a range that includes
// characters dnf does not allow in a repo id. cloud-init replaces spaces with "-".
var yumRepoIDPattern = regexp.MustCompile(`^[0-9a-zA-Z _.:-]+$`)
var permissionsPattern = regexp.MustCompile(`^(?:0o)?[0-7]+$`)
var yumOptionNamePattern = regexp.MustCompile(`^[0-9a-zA-Z_]+$`)

func countTrue(conditions ...bool) int {
	count := 0
	for _, condition := range conditions {
		if condition {
			count++
		}
	}
	return count
}

// validateEither requires exactly one of a and b, reporting neither or both otherwise.
func validateEither(errs *ValidationErrors, path string, a, b bool, neither, both string) bool {
	switch {
	case a && b:
		errs.add(path, both)
	case !a && !b:
		errs.add(path, neither)
	}
	return a != b
}

func validateStringOrStringSlice(errs *ValidationErrors, path string, value *StringOrStringSlice) bool {
	return value != nil && validateEither(errs, path, value.String != "", len(value.List) > 0,
		"must define either String or List", "must define exactly one of String or List")
}

func validateRequired(errs *ValidationErrors, path, key, value string) {
	if value == "" {
		errs.add(path+"."+key, key+" is required")
	}
}

func validateNonEmptyStrings(errs *ValidationErrors, path string, items []string, message string) {
	for i, item := range items {
		if item == "" {
			errs.add(formatIndex(path, i), message)
		}
	}
}

// isEmptyStruct reports whether omitempty would drop every field of v.
func isEmptyStruct(v any) bool {
	rv := reflect.ValueOf(v)
	for i := range rv.NumField() {
		field := rv.Field(i)
		switch field.Kind() {
		case reflect.Slice, reflect.Map:
			if field.Len() > 0 {
				return false
			}
		default:
			if !field.IsZero() {
				return false
			}
		}
	}
	return true
}

func sortedKeys[M ~map[string]V, V any](m M) []string {
	return slices.Sorted(maps.Keys(m))
}

func asStringKeyMap(value any) (map[string]any, bool) {
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return nil, false
	}
	out := make(map[string]any, rv.Len())
	for _, key := range rv.MapKeys() {
		out[key.String()] = rv.MapIndex(key).Interface()
	}
	return out, true
}

// plainScalar unwraps pointers and named types, so that untyped maps accept the same
// strings and booleans that yaml.v3 writes. It returns other values unchanged.
func plainScalar(value any) any {
	switch rv := reflect.Indirect(reflect.ValueOf(value)); rv.Kind() {
	case reflect.String:
		return rv.String()
	case reflect.Bool:
		return rv.Bool()
	default:
		return value
	}
}

// validateInlineMapKeys rejects inlined keys that shadow a yaml-tagged field of owner.
func validateInlineMapKeys(errs *ValidationErrors, path string, inline map[string]any, owner any) {
	for _, field := range reflect.VisibleFields(reflect.TypeOf(owner)) {
		key, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
		if _, ok := inline[key]; ok && key != "" {
			errs.add(path+"."+key, "conflicts with an inlined field")
		}
	}
}

func validateScalarMapValues(errs *ValidationErrors, path string, values map[string]any) {
	for _, key := range sortedKeys(values) {
		if key == "" {
			errs.add(path, "property names must be non-empty")
			continue
		}
		switch reflect.Indirect(reflect.ValueOf(values[key])).Kind() {
		case reflect.Bool, reflect.String,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		default:
			errs.add(path+"."+key, "must be a boolean, integer, or string")
		}
	}
}

func validateStringCollection(errs *ValidationErrors, path string, value *StringCollection) {
	if value != nil && validateEither(errs, path, len(value.List) > 0, len(value.Map) > 0,
		"must define either List or Map entries", "must define exactly one of List or Map") {
		validateUniqueStrings(errs, path, value.List)
	}
}

func validateCommandCollection(errs *ValidationErrors, path string, value *CommandCollection) {
	if value == nil || !validateEither(errs, path, len(value.List) > 0, len(value.Map) > 0,
		"must define either List or Map entries", "must define exactly one of List or Map") {
		return
	}
	validateCommands(errs, path, value.List, false)
	for _, name := range sortedKeys(value.Map) {
		validateCommand(errs, path+"."+name, value.Map[name], false)
	}
}

// validateStringListValue returns the list, or nil if any item is not a string, so that
// the indexes of the result match the document.
func validateStringListValue(errs *ValidationErrors, path string, value any, minItems int) []string {
	list := reflect.ValueOf(value)
	if list.Kind() != reflect.Slice {
		errs.add(path, "must be an array of strings")
		return nil
	}
	items := make([]string, 0, list.Len())
	for i := range list.Len() {
		item, ok := plainScalar(list.Index(i).Interface()).(string)
		if !ok {
			errs.add(formatIndex(path, i), "must be a string")
			continue
		}
		items = append(items, item)
	}

	if len(items) < list.Len() {
		return nil
	}
	if len(items) < minItems {
		errs.add(path, fmt.Sprintf("must define at least %d item(s)", minItems))
	}
	validateNonEmptyStrings(errs, path, items, "must be a non-empty string")
	return items
}

func validateUniqueStrings(errs *ValidationErrors, path string, items []string) {
	seen := make(map[string]int, len(items))
	for i, item := range items {
		if first, ok := seen[item]; ok {
			errs.add(formatIndex(path, i), fmt.Sprintf("must be unique; duplicate of index %d", first))
			continue
		}
		seen[item] = i
	}
}

func validateManageEtcHosts(errs *ValidationErrors, value *ManageEtcHostsValue) {
	if value == nil {
		return
	}
	switch value.Mode {
	case ManageEtcHostsTrue, ManageEtcHostsFalse, ManageEtcHostsLocalhost, ManageEtcHostsTemplate:
	default:
		errs.add("manage_etc_hosts", fmt.Sprintf("unsupported mode %q", value.Mode))
	}
}

func validateLocale(errs *ValidationErrors, value *LocaleValue) {
	if value == nil {
		return
	}
	validateEither(errs, "locale", value.Name != "", value.Enabled != nil,
		"must define either Name or Enabled", "cannot define both Name and Enabled")
	if value.Name == "" && valueTrue(value.Enabled) {
		errs.add("locale", "true is not a locale; set Name, or false to disable")
	}
}

func validatePackages(errs *ValidationErrors, packages []PackageEntry) {
	for i, entry := range packages {
		path := formatIndex("packages", i)
		switch {
		case entry.Inline != nil && entry.Managed == nil:
			if entry.Inline.Name == "" {
				errs.add(path, "package name is required")
			}
		case entry.Managed != nil && entry.Inline == nil:
			if len(entry.Managed.APT) == 0 && len(entry.Managed.Snap) == 0 {
				errs.add(path, "managed packages must define at least one package")
			}
			validatePackageSpecs(errs, path+".apt", entry.Managed.APT)
			validatePackageSpecs(errs, path+".snap", entry.Managed.Snap)
		default:
			errs.add(path, "must define either Inline or Managed")
		}
	}
}

func validatePackageSpecs(errs *ValidationErrors, path string, specs []PackageSpec) {
	for i, spec := range specs {
		if spec.Name == "" {
			errs.add(formatIndex(path, i), "package name is required")
		}
	}
}

func validateAPT(errs *ValidationErrors, config *APTConfig) {
	if config == nil {
		return
	}
	if isEmptyStruct(*config) {
		errs.add("apt", "must define at least one property")
	}
	if config.GenerateMirrorLists != nil {
		errs.add("apt.generate_mirrorlists", "not supported by cloud-init")
	}
	validateNonEmptyStrings(errs, "apt.disable_suites", config.DisableSuites, "must be a non-empty string")
	validateUniqueStrings(errs, "apt.disable_suites", config.DisableSuites)
	if config.DebconfSelections != nil && len(config.DebconfSelections) == 0 {
		errs.add("apt.debconf_selections", "must define at least one entry")
	}
	if _, ok := config.DebconfSelections[""]; ok {
		errs.add("apt.debconf_selections", "keys must be non-empty")
	}
	validateAPTMirrors(errs, "apt.primary", config.Primary)
	validateAPTMirrors(errs, "apt.security", config.Security)
	for _, name := range sortedKeys(config.Sources) {
		if name == "" {
			errs.add("apt.sources", "keys must be non-empty")
		}
		if config.Sources[name] == (APTSource{}) {
			errs.add(mapKeyPath("apt.sources", name), "source definition must not be empty")
		}
	}
}

func validateAPTMirrors(errs *ValidationErrors, path string, mirrors []APTMirrorConfig) {
	for i, mirror := range mirrors {
		itemPath := formatIndex(path, i)
		for _, key := range sortedKeys(mirror) {
			value := plainScalar(mirror[key])
			switch key {
			case "arches":
				validateStringListValue(errs, itemPath+".arches", value, 1)
			case "uri":
				uri, ok := value.(string)
				if !ok {
					errs.add(itemPath+".uri", "must be a string")
				} else if !validateURI(uri) {
					errs.add(itemPath+".uri", "must be an absolute URI")
				}
			case "search":
				search := validateStringListValue(errs, itemPath+".search", value, 1)
				for j, uri := range search {
					if uri != "" && !validateURI(uri) {
						errs.add(formatIndex(itemPath+".search", j), "must be an absolute URI")
					}
				}
			case "search_dns":
				if _, ok := value.(bool); !ok {
					errs.add(itemPath+".search_dns", "must be a boolean")
				}
			case "keyid", "key", "keyserver":
				if _, ok := value.(string); !ok {
					errs.add(itemPath+"."+key, "must be a string")
				}
			default:
				errs.add(itemPath+"."+key, "unsupported property")
			}
		}
		if _, ok := mirror["arches"]; !ok {
			errs.add(itemPath+".arches", "arches is required")
		}
	}
}

func validateAPKRepos(errs *ValidationErrors, config *APKReposConfig) {
	if config == nil {
		return
	}
	if *config == (APKReposConfig{}) {
		errs.add("apk_repos", "must define at least one property")
	}
	if config.AlpineRepo != nil && config.AlpineRepo.Version == "" {
		errs.add("apk_repos.alpine_repo.version", "version is required")
	}
}

func validateAPTPipelining(errs *ValidationErrors, value *IntBoolStringValue) {
	if value == nil {
		return
	}
	switch value.String {
	case "", "os", "none", "unchanged":
	default:
		errs.add("apt_pipelining", fmt.Sprintf("unsupported string value %q", value.String))
	}
	if countTrue(value.Int != nil, value.Bool != nil, value.String != "") != 1 {
		errs.add("apt_pipelining", "must define exactly one of Int, Bool, or String")
	} else if valueTrue(value.Bool) || value.Int != nil && (*value.Int < 0 || *value.Int > 5) {
		errs.add("apt_pipelining", "must be false or a depth from 0 to 5; cloud-init ignores other values")
	}
}

func validateSnapConfig(errs *ValidationErrors, config *SnapConfig) {
	if config == nil {
		return
	}
	if config.Assertions == nil && config.Commands == nil {
		errs.add("snap", "must define assertions or commands")
	}
	validateStringCollection(errs, "snap.assertions", config.Assertions)
	validateCommandCollection(errs, "snap.commands", config.Commands)
}

func validateYumRepos(errs *ValidationErrors, repoDir string, repos YumRepos) {
	if repoDir != "" && len(repos) == 0 {
		errs.add("yum_repo_dir", "yum_repo_dir requires yum_repos")
	}
	fileNames := make(map[string]string, len(repos))
	for _, name := range sortedKeys(repos) {
		repo := repos[name]
		path := mapKeyPath("yum_repos", name)
		fileName := strings.ReplaceAll(name, " ", "-")
		if first, ok := fileNames[fileName]; ok {
			errs.add(path, fmt.Sprintf("cloud-init reads this repo id as %q, the same as %q", fileName, first))
		}
		fileNames[fileName] = name
		if name == "DEFAULT" {
			errs.add(path, "DEFAULT is a reserved section name")
		}
		if !yumRepoIDPattern.MatchString(name) {
			errs.add(path, "repo id must match "+yumRepoIDPattern.String())
		}
		validateInlineMapKeys(errs, path, repo.Options, repo)
		validateScalarMapValues(errs, path, repo.Options)
		for _, optionName := range sortedKeys(repo.Options) {
			if !yumOptionNamePattern.MatchString(optionName) {
				errs.add(mapKeyPath(path, optionName), "option name must match ^[0-9a-zA-Z_]+$")
			}
			text, _ := plainScalar(repo.Options[optionName]).(string)
			validateYumText(errs, mapKeyPath(path, optionName), text)
		}
		validateYumText(errs, path+".name", repo.Name)
		validateYumText(errs, path+".baseurl", repo.BaseURL)
		validateYumText(errs, path+".metalink", repo.Metalink)
		validateYumText(errs, path+".mirrorlist", repo.MirrorList)
		if repo.BaseURL == "" && repo.Metalink == "" && repo.MirrorList == "" {
			errs.add(path, "must define one of baseurl, metalink, or mirrorlist")
		}
		if repo.BaseURL != "" && !validateURI(repo.BaseURL) {
			errs.add(path+".baseurl", "must be an absolute URI")
		}
		if repo.Metalink != "" && !validateURI(repo.Metalink) {
			errs.add(path+".metalink", "must be an absolute URI")
		}
		if repo.MirrorList != "" && !validateURI(repo.MirrorList) {
			errs.add(path+".mirrorlist", "must be an absolute URI")
		}
	}
}

func validateYumText(errs *ValidationErrors, path, value string) {
	if !hasTemplate(value) && strings.Contains(value, "%") {
		errs.add(path, "must not contain %, which makes cloud-init fail to write the repository")
	}
}

func validateZypper(errs *ValidationErrors, config *ZypperConfig) {
	if config == nil {
		return
	}
	if len(config.Repos) == 0 && len(config.Config) == 0 {
		errs.add("zypper", "must define repos or config")
	}
	for i, repo := range config.Repos {
		path := formatIndex("zypper.repos", i)
		validateInlineMapKeys(errs, path, repo.Options, repo)
		validateRequired(errs, path, "id", repo.ID)
		if repo.BaseURL == "" {
			errs.add(path+".baseurl", "baseurl is required")
		} else if !validateURI(repo.BaseURL) {
			errs.add(path+".baseurl", "must be an absolute URI")
		}
	}
}

func validateCommands(errs *ValidationErrors, path string, commands []Command, allowNull bool) {
	for i, cmd := range commands {
		validateCommand(errs, formatIndex(path, i), cmd, allowNull)
	}
}

func validateCommand(errs *ValidationErrors, path string, cmd Command, allowNull bool) {
	switch {
	case cmd.Null:
		if cmd.String != "" || len(cmd.Args) > 0 {
			errs.add(path, "must define exactly one of String, Args, or Null")
			return
		}
		if !allowNull {
			errs.add(path, "null commands are not allowed here")
		}
	case cmd.String != "" && len(cmd.Args) == 0:
	case cmd.String == "" && len(cmd.Args) > 0:
		validateExecutable(errs, path, cmd.Args)
	default:
		errs.add(path, "must define exactly one of String, Args, or Null")
	}
}

// validateExecutable requires the first argument; later ones may be empty strings.
func validateExecutable(errs *ValidationErrors, path string, args []string) {
	if len(args) == 0 {
		errs.add(path, "command is required")
	} else if args[0] == "" {
		errs.add(formatIndex(path, 0), "command must be non-empty")
	}
}

func validateWriteFiles(errs *ValidationErrors, files []WriteFile) {
	for i, file := range files {
		path := formatIndex("write_files", i)
		validateRequired(errs, path, "path", file.Path)
		switch file.Encoding {
		case "", "gz", "gzip", "gz+base64", "gzip+base64", "gz+b64", "gzip+b64", "b64", "base64", "text/plain":
		default:
			errs.add(path+".encoding", "unsupported encoding")
		}
		if file.Permissions != "" && !hasTemplate(file.Permissions) && !permissionsPattern.MatchString(file.Permissions) {
			errs.add(path+".permissions", "must be an octal mode such as 0644; cloud-init replaces others with its default")
		}
		if file.Source != nil {
			if file.Source.URI == "" {
				errs.add(path+".source.uri", "uri is required")
			} else if !validateURI(file.Source.URI) {
				errs.add(path+".source.uri", "must be an absolute URI")
			}
		}
	}
}

func validateGroups(errs *ValidationErrors, groups []GroupEntry) {
	for i, group := range groups {
		path := formatIndex("groups", i)
		if group.Name == "" {
			errs.add(path, "group name is required")
		}
		validateNonEmptyStrings(errs, path+".members", group.Members, "member names must be non-empty")
	}
}

// validateSnapUsers rejects entries that cloud-init would merge: it names every snapuser
// entry "default", the same as the image's default user.
func validateSnapUsers(errs *ValidationErrors, user *UserEntry, users []UserEntry) {
	taken := user != nil || slices.ContainsFunc(users, func(entry UserEntry) bool {
		return entry.Reference == "default" || entry.Name == "default"
	})
	for i, entry := range users {
		if entry.SnapUser == "" || entry.Name != "" {
			continue
		}
		if taken {
			errs.add(formatIndex("users", i)+".snapuser", "cannot be combined with the default user or another snapuser; cloud-init merges them into one user")
		}
		taken = true
	}
}

func validateUserEntry(errs *ValidationErrors, path string, entry *UserEntry) {
	if entry == nil {
		return
	}
	if entry.Reference != "" {
		if referenceUserHasExtras(entry) {
			errs.add(path, "reference users cannot define additional fields")
		}
		return
	}
	if entry.Name == "" && entry.SnapUser == "" {
		errs.add(path, "user must define name, snapuser, or Reference")
	}
	if entry.Name != "" && entry.SnapUser != "" {
		errs.add(path, "name and snapuser are mutually exclusive")
	}
	validateNonEmptyStrings(errs, path+".doas", entry.Doas, "doas rules must be non-empty")
	validateNonEmptyStrings(errs, path+".groups", entry.Groups, "group names must be non-empty")
	validateNonEmptyStrings(errs, path+".ssh_authorized_keys", entry.SSHAuthorizedKeys, "SSH keys must be non-empty")
	validateNonEmptyStrings(errs, path+".ssh_import_id", entry.SSHImportID, "SSH import IDs must be non-empty")
	validateNonEmptyStrings(errs, path+".sudo", entry.Sudo, "sudo rules must be non-empty")
	if entry.ExpireDate != "" && !hasTemplate(entry.ExpireDate) {
		if date, err := time.Parse(time.DateOnly, entry.ExpireDate); err != nil || date.Year() < 1 {
			errs.add(path+".expiredate", "must be a date in YYYY-MM-DD form")
		}
	}
	if valueTrue(entry.SSHRedirectUser) {
		if len(entry.SSHAuthorizedKeys) > 0 {
			errs.add(path+".ssh_authorized_keys", "cannot be combined with ssh_redirect_user")
		}
		if len(entry.SSHImportID) > 0 {
			errs.add(path+".ssh_import_id", "cannot be combined with ssh_redirect_user")
		}
	}
	if valueTrue(entry.NoCreateHome) || valueTrue(entry.System) {
		if len(entry.SSHAuthorizedKeys) > 0 {
			errs.add(path+".ssh_authorized_keys", "requires a home directory")
		}
		if len(entry.SSHImportID) > 0 {
			errs.add(path+".ssh_import_id", "requires a home directory")
		}
		if valueTrue(entry.SSHRedirectUser) {
			errs.add(path+".ssh_redirect_user", "requires a home directory")
		}
	}
}

func referenceUserHasExtras(entry *UserEntry) bool {
	fields := *entry
	fields.Reference = ""
	return !isEmptyStruct(fields)
}

func validateChPasswd(errs *ValidationErrors, config *ChPasswd) {
	if config == nil {
		return
	}
	for i, user := range config.Users {
		path := formatIndex("chpasswd.users", i)
		validateRequired(errs, path, "name", user.Name)
		switch user.Type {
		case "", PasswordTypeHash, PasswordTypeText:
			if user.Password == "" {
				errs.add(path+".password", "password is required when type is hash or text")
			}
		case PasswordTypeRandom:
			if user.Password != "" {
				errs.add(path+".password", "password must be omitted when type is RANDOM")
			}
		default:
			errs.add(path+".type", "unsupported password type")
		}
	}
}

func validateSSH(errs *ValidationErrors, cfg Config) {
	for i, keyType := range cfg.SSHGenKeyTypes {
		switch keyType {
		case SSHKeyECDSA, SSHKeyED25519, SSHKeyRSA:
		default:
			errs.add(formatIndex("ssh_genkeytypes", i), fmt.Sprintf("unsupported SSH key type %q", keyType))
		}
	}
	validateNonEmptyStrings(errs, "ssh_authorized_keys", cfg.SSHAuthorizedKeys, "SSH keys must be non-empty")
	validateNonEmptyStrings(errs, "ssh_import_id", cfg.SSHImportID, "SSH import IDs must be non-empty")
	if auth := cfg.SSHPWAuth; auth != nil {
		validateEither(errs, "ssh_pwauth", auth.Bool != nil, auth.String != "",
			"must define either Bool or String", "cannot define both Bool and String")
		switch strings.ToLower(strings.TrimSpace(auth.String)) {
		case "", "true", "1", "on", "yes", "false", "0", "off", "no", "unchanged":
		default:
			if !hasTemplate(auth.String) {
				errs.add("ssh_pwauth", "must be a boolean, yes, no, or unchanged; cloud-init ignores other values")
			}
		}
	}
	if cfg.SSHKeys != nil && *cfg.SSHKeys == (SSHKeys{}) {
		errs.add("ssh_keys", "must define at least one host key value")
	}
	if cfg.SSHConsole != nil && cfg.SSHConsole.EmitKeysToConsole == nil {
		errs.add("ssh.emit_keys_to_console", "emit_keys_to_console is required")
	}
	validateUniqueStrings(errs, "ssh_key_console_blacklist", cfg.SSHKeyConsoleBlacklist)
	validateUniqueStrings(errs, "ssh_fp_console_blacklist", cfg.SSHFPConsoleBlacklist)
}

func validateCACerts(errs *ValidationErrors, ca *CACertsConfig) {
	if ca == nil {
		return
	}
	if ca.RemoveDefaults == nil && len(ca.Trusted) == 0 {
		errs.add("ca_certs", "must define trusted certificates or remove_defaults")
	}
	validateNonEmptyStrings(errs, "ca_certs.trusted", ca.Trusted, "trusted certificates must be non-empty")
}

// fstabEscapePattern matches the octal escapes that fstab uses, such as \040.
var fstabEscapePattern = regexp.MustCompile(`\\[0-7]{3}`)

func containsSpace(value string) bool {
	return !hasTemplate(value) && strings.ContainsFunc(value, unicode.IsSpace)
}

func containsFstabEscape(value string) bool {
	return !hasTemplate(value) && fstabEscapePattern.MatchString(value)
}

func validateMounts(errs *ValidationErrors, mounts []MountEntry, defaults *MountDefaults, swap *SwapDefinition) {
	for i, mount := range mounts {
		path := formatIndex("mounts", i)
		if mount.Spec == "" {
			errs.add(path, "spec is required")
		} else if _, err := mount.MarshalYAML(); err != nil {
			errs.add(path, err.Error())
		}
		for _, value := range []string{mount.Spec, mount.File, mount.VFSType, mount.Options, mount.Freq, mount.PassNo} {
			if containsSpace(value) {
				errs.add(path, "fields must not contain whitespace, which separates them in /etc/fstab")
				break
			}
		}
		if containsFstabEscape(mount.Spec) || containsFstabEscape(mount.File) {
			errs.add(path, "spec and file must not contain octal escapes such as \\040; cloud-init 26.2 escapes the backslash again, while 25.1.4 does not")
		}
	}
	if defaults != nil {
		for i, value := range defaults {
			if value != nil && containsSpace(*value) {
				errs.add(formatIndex("mount_default_fields", i), "must not contain whitespace, which separates the fields in /etc/fstab")
			}
			if value != nil && *value == "" {
				errs.add(formatIndex("mount_default_fields", i), "must be null or non-empty string")
			} else if value == nil && i >= 2 {
				errs.add(formatIndex("mount_default_fields", i), "is required; cloud-init has no fallback for a null here")
			}
		}
	}
	if swap == nil {
		return
	}
	if containsSpace(swap.Filename) {
		errs.add("swap.filename", "must not contain whitespace, which separates the fields in /etc/fstab")
	}
	validateSizeOrValue(errs, "swap.size", swap.Size, true)
	validateSizeOrValue(errs, "swap.maxsize", swap.MaxSize, false)
}

// fsCmdPattern matches commands that cloud-init can expand with Python's % operator.
var fsCmdPattern = regexp.MustCompile(`^(?:[^%]|%%|%\((?:label|filesystem|device)\)s)*$`)

func validateDiskSetup(errs *ValidationErrors, aliases map[string]string, setups DiskSetupMap, filesystems []FilesystemSetup) {
	for _, name := range sortedKeys(aliases) {
		if name == "" {
			errs.add("device_aliases", "keys must be non-empty")
		}
		if aliases[name] == "" {
			errs.add(mapKeyPath("device_aliases", name), "alias path must be non-empty")
		}
	}
	for _, name := range sortedKeys(setups) {
		setup := setups[name]
		path := mapKeyPath("disk_setup", name)
		if name == "" {
			errs.add("disk_setup", "keys must be non-empty")
		}
		if setup.TableType != "" && setup.TableType != "mbr" && setup.TableType != "gpt" {
			errs.add(path+".table_type", "must be mbr or gpt")
		}
		if setup.Layout == nil {
			errs.add(path+".layout", "layout is required")
			continue
		}
		if setup.TableType != "gpt" && len(setup.Layout.Parts) > 4 {
			errs.add(path+".layout", "an mbr table, the default, can define at most 4 partitions")
		}
		used := 0
		for i, part := range setup.Layout.Parts {
			if i > 0 && used >= 100 {
				errs.add(path+".layout", "partitions before the last one must leave space for it")
				break
			}
			used += part.Size
			if part.Size <= 0 || part.Size > 100 {
				errs.add(formatIndex(path+".layout", i), "size must be a percentage of the disk from 1 to 100")
			}
		}
		if countTrue(setup.Layout.Remove, setup.Layout.Enabled != nil, len(setup.Layout.Parts) > 0) != 1 {
			errs.add(path+".layout", "must define exactly one of Remove, Enabled, or Parts")
		}
	}
	for i, fs := range filesystems {
		path := formatIndex("fs_setup", i)
		validateRequired(errs, path, "device", fs.Device)
		if validateStringOrStringSlice(errs, path+".cmd", fs.Cmd) && fs.Cmd.String == "" {
			errs.add(path+".cmd", "must be a string; cloud-init cannot run a list")
		} else if fs.Cmd != nil && !hasTemplate(fs.Cmd.String) && !fsCmdPattern.MatchString(fs.Cmd.String) {
			errs.add(path+".cmd", "can use % only in %(label)s, %(filesystem)s, %(device)s, and %% for a percent sign")
		}
		if validateStringOrStringSlice(errs, path+".extra_opts", fs.ExtraOpts) && fs.ExtraOpts.String != "" {
			errs.add(path+".extra_opts", "must be a list; cloud-init splits a string into characters")
		}
		if fs.Filesystem == "" && fs.Cmd == nil {
			errs.add(path+".filesystem", "filesystem or cmd is required")
		}
		if partition := fs.Partition; partition != nil &&
			validateEither(errs, path+".partition", partition.String != "", partition.Int != nil,
				"must define either String or Int", "must define exactly one of String or Int") {
			if partition.Int != nil && *partition.Int < 0 {
				errs.add(path+".partition", "must be >= 0")
			}
			switch partition.String {
			case "", "auto", "any", "none":
			default:
				errs.add(path+".partition", "string value must be auto, any, or none")
			}
		}
	}
}

func validateSizeOrValue(errs *ValidationErrors, path string, value *SizeOrValue, allowAuto bool) {
	if value == nil {
		return
	}
	if countTrue(value.Auto, value.Integer != nil, value.String != "") != 1 {
		errs.add(path, "must define exactly one of Auto, Integer, or String")
		return
	}
	if value.Auto && !allowAuto {
		errs.add(path, "auto is not supported here")
	}
	if value.Integer != nil && *value.Integer < 0 {
		errs.add(path, "must be >= 0")
	}
	if value.String != "" && !sizePattern.MatchString(value.String) {
		errs.add(path, "must be a size such as 512M or 1.5G; use AutoSize for auto")
	}
}
