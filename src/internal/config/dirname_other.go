//go:build !windows

package config

import "os"

func linkOldDir(od, nd string) { _ = os.Symlink(nd, od) }
