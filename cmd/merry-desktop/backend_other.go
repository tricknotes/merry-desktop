//go:build !windows

package main

import "github.com/tricknotes/merry-desktop/internal/vm"

// Only Windows has a VM of the app. Elsewhere the app uses the engine the user
// already runs (Colima, Docker Desktop, ...).
func newBackend() vm.Backend { return nil }
