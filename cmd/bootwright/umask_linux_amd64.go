//go:build linux && amd64

package main

import "syscall"

func restrictCreationMask() { syscall.Umask(0o077) }
