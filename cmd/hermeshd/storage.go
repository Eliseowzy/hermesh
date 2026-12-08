package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"

	machinev1 "github.com/hermeshai/hermesh/gen/go/hermesh/machine/v1"
	"github.com/hermeshai/hermesh/internal/machine"
)

func formatBytes(b uint64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func queryMachineStorage(ctx context.Context, machineDir string, openMachine func() (*machine.Machine, error)) (*machinev1.ListWorkspacesResponse, bool, error) {
	if out, ok, err := machine.ControlRequest(ctx, machineDir, "GET", "/storage", nil); ok {
		if err != nil {
			return nil, true, err
		}
		res := &machinev1.ListWorkspacesResponse{}
		if err := protojson.Unmarshal(out, res); err != nil {
			return nil, true, err
		}
		return res, true, nil
	}
	n, err := openMachine()
	if err != nil {
		return nil, false, err
	}
	defer n.Close()
	res, err := n.ListWorkspaces(ctx, false)
	return res, false, err
}

func cleanMachineStorage(ctx context.Context, machineDir string, openMachine func() (*machine.Machine, error), req *machinev1.ReleaseWorkspacesRequest) (*machinev1.ReleaseWorkspacesResponse, error) {
	body, _ := protojson.Marshal(req)
	if out, ok, err := machine.ControlRequest(ctx, machineDir, "POST", "/storage/clean", body); ok {
		if err != nil {
			return nil, err
		}
		res := &machinev1.ReleaseWorkspacesResponse{}
		if err := protojson.Unmarshal(out, res); err != nil {
			return nil, err
		}
		return res, nil
	}
	n, err := openMachine()
	if err != nil {
		return nil, err
	}
	defer n.Close()
	return n.ReleaseWorkspacesOpts(ctx, req.SessionIds, req.Force, req.CompactData), nil
}

func storageCommand(dataDir *string, openMachine func() (*machine.Machine, error)) *cobra.Command {
	machineDir := func() string { return resolveMachineDir(*dataDir) }
	var asJSON bool

	storage := &cobra.Command{
		Use:   "storage",
		Short: "Inspect and reclaim disk space used by Hermesh on this machine",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			res, _, err := queryMachineStorage(cmd.Context(), machineDir(), openMachine)
			if err != nil {
				return err
			}
			var wtBytes, safeBytes uint64
			var safeCount int
			for _, w := range res.Workspaces {
				wtBytes += w.SizeBytes
				if w.Block == machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNSPECIFIED {
					safeCount++
					safeBytes += w.SizeBytes
				}
			}
			data := res.GetData()
			totalUsed := wtBytes + data.GetTotalBytes()
			totalReclaimable := safeBytes + data.GetReclaimableBytes()

			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(map[string]any{
					"total_bytes":            totalUsed,
					"reclaimable_bytes":      totalReclaimable,
					"worktrees_count":        len(res.Workspaces),
					"worktrees_bytes":        wtBytes,
					"safe_worktrees_count":   safeCount,
					"safe_worktrees_bytes":   safeBytes,
					"worktrees_disk_free":    res.DiskFreeBytes,
					"worktrees_disk_total":   res.DiskTotalBytes,
					"data_dir":               data.GetDataDir(),
					"data_bytes":             data.GetTotalBytes(),
					"data_reclaimable_bytes": data.GetReclaimableBytes(),
					"database_bytes":         data.GetDatabaseBytes(),
					"blobs_bytes":            data.GetBlobsBytes(),
					"backups_and_logs_bytes": data.GetBackupsAndLogsBytes(),
					"data_disk_free":         data.GetDiskFreeBytes(),
					"data_disk_total":        data.GetDiskTotalBytes(),
					"separate_disk":          data.GetSeparateDisk(),
					"auto_release_worktrees": res.AutoRelease,
				})
			}

			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "total used   %s", formatBytes(totalUsed))
			if totalReclaimable > 0 {
				fmt.Fprintf(w, " (%s reclaimable without losing conversations or branches)", formatBytes(totalReclaimable))
			}
			fmt.Fprintln(w)
			if data != nil {
				fmt.Fprintf(w, "data dir     %s\n", data.DataDir)
				if data.DiskTotalBytes > 0 {
					fmt.Fprintf(w, "data disk    %s free of %s\n", formatBytes(data.DiskFreeBytes), formatBytes(data.DiskTotalBytes))
				}
				fmt.Fprintf(w, "system data  %s (databases %s, blobs %s, backups/logs %s",
					formatBytes(data.TotalBytes), formatBytes(data.DatabaseBytes), formatBytes(data.BlobsBytes), formatBytes(data.BackupsAndLogsBytes))
				if data.ReclaimableBytes > 0 {
					fmt.Fprintf(w, ", %s reclaimable", formatBytes(data.ReclaimableBytes))
				}
				fmt.Fprintln(w, ")")
			}
			fmt.Fprintf(w, "worktrees    %s across %d checkouts", formatBytes(wtBytes), len(res.Workspaces))
			if safeCount > 0 {
				fmt.Fprintf(w, " (%d clean idle, %s reclaimable)", safeCount, formatBytes(safeBytes))
			}
			fmt.Fprintln(w)
			if data.GetSeparateDisk() && res.DiskTotalBytes > 0 {
				fmt.Fprintf(w, "worktree vol %s free of %s\n", formatBytes(res.DiskFreeBytes), formatBytes(res.DiskTotalBytes))
			}
			if totalReclaimable >= 1<<20 {
				fmt.Fprintln(w, "\n→ run: hermeshd storage clean")
			}
			return nil
		},
	}
	storage.Flags().BoolVar(&asJSON, "json", false, "output storage breakdown as JSON")

	var dataOnly, forceWorktrees bool
	clean := &cobra.Command{
		Use:   "clean",
		Short: "Compact databases, prune caches/backups, and release clean idle worktrees",
		Long: `Reclaim disk space without losing any conversation transcripts or Git branches:
compacts sessions.db and hermeshd.db, prunes settled catch-up events, orphan
blobs, migration backup snapshots and rotated logs, and releases unmodified
idle task worktrees (pass --data-only to keep all worktrees on disk).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			listed, _, err := queryMachineStorage(cmd.Context(), machineDir(), openMachine)
			if err != nil {
				return err
			}
			var ids []string
			var sizeByID = map[string]uint64{}
			if !dataOnly {
				for _, w := range listed.Workspaces {
					if w.Block == machinev1.WorkspaceBlock_WORKSPACE_BLOCK_UNSPECIFIED ||
						(forceWorktrees && (w.Block == machinev1.WorkspaceBlock_WORKSPACE_BLOCK_CHANGES || w.Block == machinev1.WorkspaceBlock_WORKSPACE_BLOCK_LOCAL_FILES)) {
						ids = append(ids, w.SessionId)
						sizeByID[w.SessionId] = w.SizeBytes
					}
				}
			}
			res, err := cleanMachineStorage(cmd.Context(), machineDir(), openMachine, &machinev1.ReleaseWorkspacesRequest{
				SessionIds:  ids,
				Force:       forceWorktrees,
				CompactData: true,
			})
			if err != nil {
				return err
			}
			var releasedCount int
			var releasedBytes uint64
			for _, r := range res.Results {
				if r.Released {
					releasedCount++
					releasedBytes += sizeByID[r.SessionId]
				}
			}
			totalFreed := releasedBytes + res.FreedDataBytes
			fmt.Fprintf(cmd.OutOrStdout(), "✓ Freed %s (%d worktrees: %s, databases and caches: %s)\n",
				formatBytes(totalFreed), releasedCount, formatBytes(releasedBytes), formatBytes(res.FreedDataBytes))
			if res.DataError != "" {
				return errors.New(res.DataError)
			}
			return nil
		},
	}
	clean.Flags().BoolVar(&dataOnly, "data-only", false, "only compact databases and caches; leave all worktrees on disk")
	clean.Flags().BoolVar(&forceWorktrees, "force-worktrees", false, "also release idle worktrees with uncommitted local changes")

	storage.AddCommand(clean)
	return storage
}
