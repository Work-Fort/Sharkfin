// SPDX-License-Identifier: Apache-2.0
package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/Work-Fort/sharkfin/pkg/seqrewrite"
)

func newSeqMapCmd() *cobra.Command {
	var maxID int64
	var output string
	cmd := &cobra.Command{
		Use:   "seq-map",
		Short: "Export the global message id -> per-channel seq map (cutover map)",
		Long: `Writes {"cutoff_max_id": N, "channels": {"<channel>": {"<old_id>": <seq>}}}
for every message with id <= --max-id (default: all messages). Freeze this map
at cutover and feed it to "rewrite-text" to rewrite Hive and Flow references.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("max-id") && maxID <= 0 {
				return errors.New("--max-id must be positive")
			}
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()
			m, err := seqrewrite.BuildMap(s, maxID)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if output != "" && output != "-" {
				f, err := os.Create(output)
				if err != nil {
					return err
				}
				defer f.Close()
				out = f
			}
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			if err := enc.Encode(m); err != nil {
				return err
			}
			if output != "" && output != "-" {
				fmt.Fprintf(cmd.ErrOrStderr(), "wrote seq map (cutoff_max_id %d, %d channels) to %s\n", m.CutoffMaxID, len(m.Channels), output)
			}
			return nil
		},
	}
	cmd.Flags().Int64Var(&maxID, "max-id", 0, "Only include messages with id <= this global id")
	cmd.Flags().StringVarP(&output, "output", "o", "", "Write the map to this file instead of stdout")
	return cmd
}

func newRewriteRefsCmd() *cobra.Command {
	var maxID int64
	var apply, force bool
	cmd := &cobra.Command{
		Use:   "rewrite-refs --max-id <N>",
		Short: "Rewrite pre-cutover #channel#<id> references in message bodies to seqs",
		Long: `Rewrites #channel#<old_id>, #channel/<old_id> and ?channel=<ch>&message_id=<old_id>
in the bodies of messages with id <= --max-id, using the seq map of those same
messages. Dry run by default; --apply writes in one transaction and records a
guard so a second apply is refused unless --force.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if maxID <= 0 {
				return errors.New("--max-id is required and must be positive")
			}
			s, err := openStore(cmd)
			if err != nil {
				return err
			}
			defer s.Close()
			res, err := seqrewrite.RewriteStore(s, maxID, !apply, force)
			if errors.Is(err, seqrewrite.ErrAlreadyRewritten) {
				return fmt.Errorf("%w (previous cutoff %s)", err, res.PreviousCutoff)
			}
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			for _, smp := range res.Samples {
				fmt.Fprintf(out, "id=%d\n  - %s\n  + %s\n", smp.ID, oneLine(smp.Before), oneLine(smp.After))
			}
			mode := "dry run (pass --apply to write)"
			if res.Applied {
				mode = "applied"
			}
			fmt.Fprintf(out, "%s: scanned %d messages <= id %d, %d messages changed, %d references rewritten\n",
				mode, res.Scanned, res.CutoffMaxID, res.ChangedMessages, res.Replacements)
			return nil
		},
	}
	cmd.Flags().Int64Var(&maxID, "max-id", 0, "Cutover: highest global message id to rewrite (required)")
	cmd.Flags().BoolVar(&apply, "apply", false, "Write the changes (default is a dry run)")
	cmd.Flags().BoolVar(&force, "force", false, "Re-run even if a previous apply was recorded")
	return cmd
}

func newRewriteTextCmd() *cobra.Command {
	var mapPath string
	cmd := &cobra.Command{
		Use:   "rewrite-text --map <seq-map.json>",
		Short: "Rewrite #channel#<id> references in stdin to seqs (for Hive/Flow text)",
		Long: `Reads text on stdin and writes it to stdout with every reference found in
the frozen seq map rewritten to its seq. Prints the replacement count to stderr.
Does not touch the database.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if mapPath == "" {
				return errors.New("--map is required")
			}
			raw, err := os.ReadFile(mapPath)
			if err != nil {
				return err
			}
			var m seqrewrite.Map
			if err := json.Unmarshal(raw, &m); err != nil {
				return fmt.Errorf("parse %s: %w", mapPath, err)
			}
			in, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				return err
			}
			out, n := m.Rewrite(string(in))
			if _, err := io.WriteString(cmd.OutOrStdout(), out); err != nil {
				return err
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "rewrote %d references\n", n)
			return nil
		},
	}
	cmd.Flags().StringVar(&mapPath, "map", "", "Seq map JSON from \"sharkfin admin seq-map\"")
	return cmd
}

func oneLine(s string) string {
	const max = 200
	r := []rune(lineCollapser.Replace(s))
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return string(r)
}
