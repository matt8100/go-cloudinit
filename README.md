# go-cloudinit

A Go library for building, validating, and rendering `#cloud-config` documents.

It gives you a typed `Config` struct modeled on cloud-init's schema, so programs can produce
cloud-config on the fly instead of templating YAML strings by hand. It only writes documents:
unmarshaling existing cloud-config into `Config` is not supported. Rendering and validation are
both pure Go — no external tooling is needed at runtime.

## Contents

- [Installation](#installation)
- [Quick start](#quick-start)
- [Core API](#core-api)
  - [Vendor extensions](#vendor-extensions)
- [Working with optional and union values](#working-with-optional-and-union-values)
- [Validation](#validation)
- [Supported modules](#supported-modules)
- [Development](#development)
- [Project layout](#project-layout)
- [License](#license)

## Installation

```sh
go get github.com/matt8100/go-cloudinit
```

```go
import "github.com/matt8100/go-cloudinit"   // package name is cloudinit
```

Requires Go 1.24 or newer. The only dependency is `go.yaml.in/yaml/v3`.

## Quick start

```go
package main

import (
	"fmt"

	"github.com/matt8100/go-cloudinit"
)

func main() {
	cfg := cloudinit.Config{
		Hostname:      "web-01",
		PackageUpdate: cloudinit.Bool(true),
		Packages: []cloudinit.PackageEntry{
			cloudinit.Package("curl"),
			cloudinit.VersionedPackage("jq", "1.6-2"),
		},
		WriteFiles: []cloudinit.WriteFile{
			{
				Path:    "/etc/motd",
				Content: "managed by go-cloudinit\n",
			},
		},
		RunCmd: []cloudinit.Command{
			cloudinit.ShellCommand("echo ready"),
		},
	}

	out, err := cfg.Render()
	if err != nil {
		panic(err)
	}

	fmt.Print(string(out))
}
```

Output:

```yaml
#cloud-config
hostname: web-01
package_update: true
packages:
    - curl
    - - jq
      - 1.6-2
runcmd:
    - echo ready
write_files:
    - path: /etc/motd
      content: |
        managed by go-cloudinit
```

## Core API

| Symbol | Purpose |
| --- | --- |
| `Config` | The whole document. Each supported top-level key is a field. |
| `(Config) Render() ([]byte, error)` | Validates, then returns the full document including the `#cloud-config` header. |
| `(Config) String() (string, error)` | Same as `Render`, as a `string`. |
| `(Config) Validate() error` | Validates without rendering. Returns `ValidationErrors`. |
| `(Config) MarshalYAML()` | Validates, then marshals. Lets a `Config` be a field or map value in a larger `go.yaml.in/yaml/v3` document. |
| `Header` | The `"#cloud-config\n"` prefix constant. |
| `TrimmedYAML([]byte) string` | Strips surrounding whitespace from rendered YAML; handy in tests. |
| `SupportedModules` / `SupportedModuleSet()` | The list (and set form) of top-level keys this package models. |
| `Config.Extra` | Inline map for top-level keys not modeled by `Config`. |

`Render` always validates first and returns an error instead of an invalid document. The contents of
`Extra` are the exception: they are rendered as given.

To put a `Config` in a larger document, use it as an ordinary field or map value, and marshal the
document with `go.yaml.in/yaml/v3`:

- Other YAML packages, **including `gopkg.in/yaml.v3`**, call `MarshalYAML` too but write the result
  incorrectly, without an error. With those, put the output of `String` in your document instead.
- JSON encoders, and YAML packages that work through JSON such as `sigs.k8s.io/yaml`, ignore the YAML
  tags and skip validation. Use `String` there too.
- Do not embed `Config` in a struct or tag it `yaml:",inline"`. Embedding drops the struct's other
  fields, and inlining skips validation.

### Vendor extensions

Top-level keys that `Config` does not model go in `Extra`, which is inlined into the rendered
document. Use it for vendor-specific keys, and for cloud-init keys that have no typed field, such as
`output`, `merge_how`, `reporting`, and `vendor_data`:

```go
cfg := cloudinit.Config{
	Hostname: "web-01",
	Extra: cloudinit.RawObject{
		"vendor_data_hook": map[string]any{"enabled": true},
	},
}
```

Extension names must be non-empty and must not collide with a module `Config` already supports —
validation reports `extra.<name>: conflicts with a supported module` if they do. Nothing else about
them is checked.

cloud-init's own schema does not allow unknown top-level keys, so `cloud-init schema` rejects a
document that contains vendor-specific ones.

## Working with optional and union values

Cloud-init distinguishes "unset" from "set to false" or "set to zero", and many keys accept more
than one YAML type. The package handles both with small constructors rather than raw literals.

**Pointer helpers** for optional scalars — `Bool`, `Int`, `Int64`, `StringPtr`:

```go
cfg.PackageUpgrade = cloudinit.Bool(false) // emits `package_upgrade: false`, not omitted
```

**Empty values:** empty strings, lists and maps count as unset and are omitted, so cloud-init uses its
default.

**Users:** an empty `Users` is omitted, which keeps the image's default user. Set `NoUsers: true` to render
`users: []` and create no users at all. `UserReference("default")` in `Users` stands for the default user.
`Config.User` instead changes the default user: `&UserEntry{Name: name}` *renames* it, and so does
`DefaultUserReference(name)`, in a form cloud-init deprecates.

**Union helpers** for keys that accept multiple shapes:

| Area | Constructors |
| --- | --- |
| Commands | `ShellCommand`, `ExecCommand`, `NullCommand` |
| Packages | `Package`, `VersionedPackage`, `APTPackages`, `SnapPackages` |
| Users and groups | `Group`, `UserReference`, `DefaultUserReference` |
| Scalars | `BoolValue`, `StringValue`, `IntValue`, `IntBoolValue`, `IntStringValue` |
| Nullable strings | `StringSetting`, `NullSetting` |
| Hosts and locale | `ManageEtcHostsEnabled`, `ManageEtcHostsDisabled`, `ManageEtcHostsLocalhostValue`, `Locale`, `LocaleEnabled` |
| Storage | `AutoSize`, `BytesSize`, `HumanSize`, `RemoveLayout`, `SimpleLayout` |
| Power state | `DelayNow`, `DelayMinutes`, `ConditionAlways`, `ConditionCommand`, `ConditionString` |
| Misc | `ResizeRootFSEnabled`, `ResizeRootFSBackground`, `PhoneHomeAllFields`, `RsyslogContent`, `RsyslogFile` |

For example, `ShellCommand("echo ready")` renders as a string and `ExecCommand("echo", "ready")`
renders as a list, matching how cloud-init reads each form.

## Validation

`Validate` collects problems from the whole document rather than stopping at the first, and reports each one with a
precise field path:

```go
cfg := cloudinit.Config{
	Packages:   []cloudinit.PackageEntry{cloudinit.Package("")},
	WriteFiles: []cloudinit.WriteFile{{Path: "/etc/motd", Encoding: "rot13"}},
}

if err := cfg.Validate(); err != nil {
	fmt.Println(err)
}
```

```
packages[0]: package name is required
write_files[0].encoding: unsupported encoding
```

To inspect failures individually, unwrap to the typed collection:

```go
var errs cloudinit.ValidationErrors
if errors.As(err, &errs) {
	for _, e := range errs {
		fmt.Println(e.Path, "->", e.Message)
	}
}
```

`ValidationErrors` is a `[]ValidationError`, each with a `Path` and `Message`.

Some rules are deliberately stricter than the upstream schema, usually because cloud-init itself fails
on or ignores the value. Among them:

- `ansible` requires `install_method` and `package_name`; `chef` requires `server_url` and
  `validation_name`; each `disk_setup` entry requires `layout`.
- `yum_repo_dir` requires `yum_repos`, and `resolv_conf` requires `manage_resolv_conf: true`.
- `fs_setup` requires `device` and one of `filesystem` or `cmd`. `cmd` must be a string and
  `extra_opts` a list. An `mbr` layout can have at most 4 partitions, and partition sizes are
  percentages of the disk, from 1 to 100, that must leave space for the last partition.
- `mount_default_fields` needs the last four fields, because cloud-init has no fallback for a null.
- `mounts` entries cannot have a gap or contain whitespace. Their paths cannot use octal escapes such as
  `\040` either, because cloud-init versions differ in how they write them to `/etc/fstab`.
- Commands cannot be empty, and `write_files` permissions must be octal.
- `lxd.preseed` excludes `init` and `bridge`, and a bridge address needs its netmask.
- `rh_subscription` credentials and `salt_minion` keys must come in pairs, and `service-level` needs `auto-attach`.
- User SSH keys exclude `system` and `no_create_home`. `users` can hold one `snapuser` entry, and not
  together with the default user.
- `locale` can be a name or `false`, not `true`. `yum_repos` values cannot contain `%`.
- Strings must be valid UTF-8, except `write_files` content, `random_seed` data and `RawObject` contents.
- `user.ssh_import_id` is rejected in favor of the top-level key, as is `password` together with
  `chpasswd.users`. A string `ssh_pwauth` must be a boolean word or `unchanged`.
- `apt_pipelining` must be `false`, 0 to 5, or a mode name. A custom `ntp_client` needs a full `config`.
- `wireguard` interfaces require `name`, `config_path` and `content`; `rsyslog.remotes` must parse.

Some rules are looser, because cloud-init itself handles these values but its schema rejects them:
IPv6 addresses as `ntp` servers, integer `fs_setup` partitions, and Jinja expressions such as
`{{ v1.instance_id }}` in URLs and `ntp` host names. cloud-init expands those only when the document starts with a
`## template: jinja` line, which you must add to the rendered output yourself. The template is expanded before the YAML is
parsed, so YAML escapes inside an expression break it: prefer `v1.region` to quoted forms such as
`ds["meta_data"]`, above all in text with control characters or a leading blank line. Validation does not
check the format of a URL, `ntp` host, `mounts` field, `yum_repos` value, `fs_setup` command, permission, expiry
date or `ssh_pwauth` that contains Jinja.

## Supported modules

The package models a broad slice of the cloud-config surface. `SupportedModules` is the
authoritative list; by area:

- **Host identity** — `hostname`, `fqdn`, `prefer_fqdn_over_hostname`, `preserve_hostname`,
  `create_hostname_file`, `manage_etc_hosts`
- **Localization** — `locale`, `locale_configfile`, `timezone`, `keyboard`
- **Packages** — `package_update`, `package_upgrade`, `package_reboot_if_required`, `packages`,
  `apt`, `apt_pipelining`, `apk_repos`, `snap`, `yum_repos`, `yum_repo_dir`, `zypper`
- **Commands and files** — `bootcmd`, `runcmd`, `write_files`
- **Users and auth** — `users`, `user`, `groups`, `password`, `chpasswd`, `disable_root`,
  `disable_root_opts`
- **SSH** — `ssh`, `ssh_keys`, `ssh_authorized_keys`, `ssh_import_id`, `ssh_pwauth`,
  `ssh_genkeytypes`, `ssh_deletekeys`, `ssh_publish_hostkeys`, `ssh_quiet_keygen`,
  `allow_public_ssh_keys`, `no_ssh_fingerprints`, `authkey_hash`, `ssh_key_console_blacklist`,
  `ssh_fp_console_blacklist`
- **Storage** — `mounts`, `mount_default_fields`, `swap`, `disk_setup`, `fs_setup`,
  `device_aliases`, `growpart`, `resize_rootfs`
- **System and lifecycle** — `ca_certs`, `ntp`, `resolv_conf`, `manage_resolv_conf`, `random_seed`,
  `phone_home`, `power_state`, `final_message`, `updates`, `fan`, `grub_dpkg`, `byobu_by_default`,
  `disable_ec2_metadata`, `wireguard`
- **Configuration management** — `ansible`, `chef`, `puppet`, `salt_minion`, `mcollective`,
  `landscape`, `lxd`, `rsyslog`, `spacewalk`, `rh_subscription`
- **Ubuntu-specific** — `autoinstall`, `drivers`, `ubuntu_pro`

## Development

```sh
gofmt -w *.go      # format
go test ./...      # build and verify — the main development check
go test ./... -run TestName
```

This repo ships no binary, so `go test ./...` is the compile-and-verify command.

### Integration testing

When the `cloud-init` binary is on `PATH`, `go test ./...` additionally renders fixtures and checks
them against the real schema:

```sh
cloud-init schema -c <rendered-file> -t cloud-config
```

One more test reads rendered values back with PyYAML, the parser cloud-init uses. Without the binary or
PyYAML, those tests skip. They were last verified against cloud-init 26.2; an older version can reject
keys that this package supports. You can also run the check by hand on any rendered document.

## Project layout

| Path | Contents |
| --- | --- |
| `config.go` | `Config` struct and `SupportedModules` |
| `render.go` | Rendering and YAML marshaling |
| `validate.go`, `validate_modules.go`, `validate_system.go`, `validate_integrations.go` | Validation entry point and per-module rules |
| `errors.go` | `ValidationError` / `ValidationErrors` |
| `helpers.go` | Pointer helpers and union value types |
| `commands.go`, `files.go`, `users.go`, `ssh.go`, `certs.go` | Command, file, user, and auth types |
| `packages.go`, `storage.go`, `system.go`, `integrations.go` | Module types by feature area |
| `cloudinit_test.go`, `example_test.go` | Unit and regression tests, and the runnable examples above |
| `integration_test.go` | Optional `cloud-init schema` verification |

See `AGENTS.md` for contribution conventions.

## License

[MIT](LICENSE)
