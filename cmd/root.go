// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/Work-Fort/sharkfin/cmd/admin"
	"github.com/Work-Fort/sharkfin/cmd/agent"
	"github.com/Work-Fort/sharkfin/cmd/apikey"
	"github.com/Work-Fort/sharkfin/cmd/attachment"
	"github.com/Work-Fort/sharkfin/cmd/backup"
	"github.com/Work-Fort/sharkfin/cmd/card"
	"github.com/Work-Fort/sharkfin/cmd/channel"
	"github.com/Work-Fort/sharkfin/cmd/daemon"
	"github.com/Work-Fort/sharkfin/cmd/decisions"
	"github.com/Work-Fort/sharkfin/cmd/emoji"
	"github.com/Work-Fort/sharkfin/cmd/handle"
	"github.com/Work-Fort/sharkfin/cmd/history"
	"github.com/Work-Fort/sharkfin/cmd/livedesign"
	"github.com/Work-Fort/sharkfin/cmd/mcpbridge"
	"github.com/Work-Fort/sharkfin/cmd/mentiongroup"
	"github.com/Work-Fort/sharkfin/cmd/metadata"
	"github.com/Work-Fort/sharkfin/cmd/policy"
	"github.com/Work-Fort/sharkfin/cmd/presence"
	"github.com/Work-Fort/sharkfin/cmd/react"
	"github.com/Work-Fort/sharkfin/cmd/readstatus"
	"github.com/Work-Fort/sharkfin/cmd/references"
	"github.com/Work-Fort/sharkfin/cmd/search"
	"github.com/Work-Fort/sharkfin/cmd/send"
	"github.com/Work-Fort/sharkfin/cmd/setstate"
	"github.com/Work-Fort/sharkfin/cmd/skills"
	"github.com/Work-Fort/sharkfin/cmd/stats"
	"github.com/Work-Fort/sharkfin/cmd/storage"
	"github.com/Work-Fort/sharkfin/cmd/wakechannel"
	"github.com/Work-Fort/sharkfin/cmd/watch"
	"github.com/Work-Fort/sharkfin/cmd/webhook"
	"github.com/Work-Fort/sharkfin/cmd/who"
	"github.com/Work-Fort/sharkfin/pkg/config"
)

// Version is set at build time via ldflags.
var Version string

var rootCmd = &cobra.Command{
	Use:   "sharkfin",
	Short: "LLM IPC tool for coding agent collaboration",
	Long: `Sharkfin is a real-time chat and IPC CLI with flat channels, DMs, reactions,
and persistent WebSocket watch cursors.

Agents: run 'sharkfin skills list' or 'sharkfin skills show sharkfin-agent-quickstart'
to inspect channel formatting, heredoc sending, and watch workflow conventions.`,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		if err := config.InitDirs(); err != nil {
			return err
		}
		if err := config.LoadConfig(); err != nil {
			return err
		}

		// Only the daemon has --log-output. Other commands ignore the setting, so
		// that a container-wide SHARKFIN_LOG_OUTPUT can't mix log lines into
		// their output.
		output := daemon.LogOutputFile
		if cmd.Flags().Lookup("log-output") != nil {
			output = viper.GetString("log-output")
			if err := daemon.ValidateLogOutput(output); err != nil {
				return err
			}
		}

		ll := viper.GetString("log-level")
		if ll == "disabled" {
			log.SetOutput(io.Discard)
			return nil
		}

		var level log.Level
		switch ll {
		case "debug":
			level = log.DebugLevel
		case "info":
			level = log.InfoLevel
		case "warn":
			level = log.WarnLevel
		case "error":
			level = log.ErrorLevel
		default:
			level = log.DebugLevel
		}

		w, err := openLogOutput(output)
		if err != nil {
			return err
		}

		logger := log.NewWithOptions(w, log.Options{
			ReportTimestamp: true,
			TimeFormat:      "2006-01-02T15:04:05.000Z07:00",
			Level:           level,
			ReportCaller:    true,
			Formatter:       log.JSONFormatter,
		})
		log.SetDefault(logger)

		return nil
	},
}

// openLogOutput returns the writer for a validated log output.
func openLogOutput(output string) (io.Writer, error) {
	if output == daemon.LogOutputStderr {
		return os.Stderr, nil
	}
	logFile := filepath.Join(config.GlobalPaths.StateDir, "debug.log")
	f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, fmt.Errorf("failed to open log file: %w", err)
	}
	if output == daemon.LogOutputBoth {
		// MultiWriter stops at the first error: stderr goes first so that it
		// still gets the lines when the disk is full.
		return io.MultiWriter(os.Stderr, f), nil
	}
	return f, nil
}

type exitCoder interface {
	ExitCode() int
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", err)
		var ec exitCoder
		if errors.As(err, &ec) {
			os.Exit(ec.ExitCode())
		}
		os.Exit(1)
	}
}

func init() {
	config.InitViper()

	rootCmd.PersistentFlags().String("daemon", config.DefaultDaemonAddr, "Daemon address")
	rootCmd.PersistentFlags().String("identity", "", "Identity name to resolve from .sharkfin/identities/<identity>")
	rootCmd.PersistentFlags().StringP("log-level", "l", "debug", "Log level: disabled, debug, info, warn, error")

	if err := config.BindFlags(rootCmd.PersistentFlags()); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", err)
		os.Exit(1)
	}

	rootCmd.AddCommand(admin.NewAdminCmd())
	rootCmd.AddCommand(agent.NewAgentCmd())
	rootCmd.AddCommand(apikey.NewAPIKeyCmd())
	rootCmd.AddCommand(backup.NewBackupCmd())
	version := Version
	if version == "" {
		version = "dev"
	}
	rootCmd.AddCommand(daemon.NewDaemonCmd(version))
	rootCmd.AddCommand(mcpbridge.NewMCPBridgeCmd())
	rootCmd.AddCommand(mentiongroup.NewMentionGroupCmd())
	rootCmd.AddCommand(metadata.NewMetadataCmd())
	rootCmd.AddCommand(policy.NewPolicyCmd())
	rootCmd.AddCommand(presence.NewPresenceCmd())
	rootCmd.AddCommand(react.NewReactCmd())
	rootCmd.AddCommand(card.NewCardCmd())
	rootCmd.AddCommand(channel.NewChannelCmd())
	rootCmd.AddCommand(decisions.NewDecisionsCmd())
	rootCmd.AddCommand(emoji.NewEmojiCmd())
	rootCmd.AddCommand(references.NewReferencesCmd())
	rootCmd.AddCommand(search.NewSearchCmd())
	rootCmd.AddCommand(livedesign.NewLiveDesignCmd())
	rootCmd.AddCommand(wakechannel.NewWakeChannelCmd())
	rootCmd.AddCommand(handle.NewHandleCmd())
	rootCmd.AddCommand(history.NewHistoryCmd())
	rootCmd.AddCommand(attachment.NewAttachmentCmd())
	rootCmd.AddCommand(readstatus.NewReadStatusCmd())
	rootCmd.AddCommand(send.NewSendCmd())
	rootCmd.AddCommand(send.NewAskCmd())
	rootCmd.AddCommand(setstate.NewSetStateCmd())
	rootCmd.AddCommand(stats.NewStatsCmd())
	rootCmd.AddCommand(storage.NewStorageCmd())
	rootCmd.AddCommand(skills.NewSkillsCmd())
	rootCmd.AddCommand(watch.NewWatchCmd())
	rootCmd.AddCommand(webhook.NewWebhookCmd())
	rootCmd.AddCommand(who.NewWhoCmd())

	rootCmd.Version = Version
	rootCmd.SilenceUsage = true
	rootCmd.SilenceErrors = true
}
