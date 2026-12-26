package cloudinit_test

import (
	"errors"
	"fmt"

	"github.com/matt8100/go-cloudinit"
)

func ExampleConfig_Render() {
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
	// Output:
	// #cloud-config
	// hostname: web-01
	// package_update: true
	// packages:
	//     - curl
	//     - - jq
	//       - 1.6-2
	// runcmd:
	//     - echo ready
	// write_files:
	//     - path: /etc/motd
	//       content: |
	//         managed by go-cloudinit
}

func ExampleConfig_Validate() {
	cfg := cloudinit.Config{
		Packages:   []cloudinit.PackageEntry{cloudinit.Package("")},
		WriteFiles: []cloudinit.WriteFile{{Path: "/etc/motd", Encoding: "rot13"}},
	}

	err := cfg.Validate()
	fmt.Println(err)

	var errs cloudinit.ValidationErrors
	if errors.As(err, &errs) {
		for _, e := range errs {
			fmt.Println(e.Path, "->", e.Message)
		}
	}
	// Output:
	// packages[0]: package name is required
	// write_files[0].encoding: unsupported encoding
	// packages[0] -> package name is required
	// write_files[0].encoding -> unsupported encoding
}
