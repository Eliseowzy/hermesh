//go:build ios

package machine

import (
	"context"
	"errors"
)

var errIOSNoMachine = errors.New("iOS does not run an execution machine")

func userProcesses() (procCount, error)                      { return procCount{}, errIOSNoMachine }
func diskSpace(string) (free, size uint64, ok bool)          { return 0, 0, false }
func openFiles() (open, limit uint64, ok bool)               { return 0, 0, false }
func workspaceBytes(context.Context, string) (uint64, error) { return 0, errIOSNoMachine }
func providerLocalDisk(string) bool                          { return false }
func dirWritable(string) bool                                { return false }
