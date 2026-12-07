//go:build !linux || !amd64

package vipprobelocal

import "github.com/crmarques/bootwright/internal/containercluster/vipprobe"

func New() vipprobe.Probe { return nil }
