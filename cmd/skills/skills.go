// SPDX-License-Identifier: Apache-2.0
package skills

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

//go:embed skills/*.md
var embeddedSkills embed.FS

type skillDoc struct {
	name        string
	description string
	body        string
}

// NewSkillsCmd creates the skills subcommand for reading embedded agent guides.
func NewSkillsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skills",
		Short: "Read embedded agent skills for Sharkfin CLI workflows",
		Long: `Embedded skills document Sharkfin CLI conventions, credential resolution,
flat-channel formatting, reactions, and non-polling watch patterns.
Read them once at the start of an agent session.`,
		Example: `  sharkfin skills list
  sharkfin skills show sharkfin-agent-quickstart`,
	}

	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newShowCmd())

	return cmd
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List available embedded skills",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			docs, err := loadSkills()
			if err != nil {
				return err
			}
			for _, d := range docs {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", d.name, d.description); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func newShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show <name>",
		Short: "Print a skill's full Markdown instructions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := strings.TrimSpace(args[0])
			docs, err := loadSkills()
			if err != nil {
				return err
			}
			names := make([]string, 0, len(docs))
			for _, d := range docs {
				names = append(names, d.name)
				if d.name == target {
					_, err := fmt.Fprint(cmd.OutOrStdout(), d.body)
					return err
				}
			}
			return fmt.Errorf("unknown skill %q (available: %s)", target, strings.Join(names, ", "))
		},
	}
}

func loadSkills() ([]skillDoc, error) {
	entries, err := fs.ReadDir(embeddedSkills, "skills")
	if err != nil {
		return nil, fmt.Errorf("read embedded skills: %w", err)
	}
	docs := make([]skillDoc, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		raw, err := embeddedSkills.ReadFile("skills/" + entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read skill %s: %w", entry.Name(), err)
		}
		fallbackName := strings.TrimSuffix(entry.Name(), ".md")
		name, desc := parseFrontmatter(string(raw), fallbackName)
		body := string(raw)
		if !strings.HasSuffix(body, "\n") {
			body += "\n"
		}
		docs = append(docs, skillDoc{
			name:        name,
			description: desc,
			body:        body,
		})
	}
	sort.Slice(docs, func(i, j int) bool {
		return docs[i].name < docs[j].name
	})
	return docs, nil
}

func parseFrontmatter(raw, fallbackName string) (name, description string) {
	name = fallbackName
	lines := strings.Split(raw, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return name, description
	}
	for _, line := range lines[1:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" {
			break
		}
		key, val, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		switch strings.TrimSpace(key) {
		case "name":
			if val != "" {
				name = val
			}
		case "description":
			description = val
		}
	}
	return name, description
}
