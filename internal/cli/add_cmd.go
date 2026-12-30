package cli

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cyb3r1n1t14t1v3/ghostx/internal/link"
)

// newAddCmd adds a share link or a subscription URL.
func newAddCmd(deps *Deps) *cobra.Command {
	var name, userAgent string
	cmd := &cobra.Command{
		Use:   "add <vless://|vmess://|https://subscription-url> [name]",
		Short: "Add a share link or subscription URL",
		Long: "Adds a subscription URL (resolved into connection links) or a single\n" +
			"share link (vless/vmess/trojan/ss/hysteria2). Share links are stored in a\n" +
			"subscription named after [name] (default: \"manual\"), replacing entries\n" +
			"with the same tag.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw := strings.TrimSpace(args[0])
			if u, err := url.Parse(raw); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
				// Subscription URL: same flow as `ghx sub add`.
				entry, err := fetchEntry(cmd.Context(), deps, raw, name, userAgent)
				if err != nil {
					return err
				}
				if err := deps.Store.Upsert(entry); err != nil {
					return err
				}
				if deps.Store.Active() == "" {
					_ = deps.Store.SetActive(entry.Name)
				}
				fmt.Printf("Added subscription %q (%d servers).\n", entry.Name, len(entry.Links))
				return nil
			}
			// Single share link.
			srv, err := link.Parse(raw)
			if err != nil {
				return fmt.Errorf("not a subscription URL and not a parsable share link: %w", err)
			}
			prof := "manual"
			if name != "" {
				prof = name
			}
			if len(args) > 1 {
				prof = args[1]
			}
			entry, _ := deps.Store.Find(prof)
			links := entry.Links
			replaced := false
			for i, l := range links {
				if s, err := link.Parse(l); err == nil && s.Tag == srv.Tag {
					links[i] = raw
					replaced = true
					break
				}
			}
			if !replaced {
				links = append(links, raw)
			}
			entry.Name = prof
			entry.Links = links
			entry.UpdatedAt = time.Now().Format(time.RFC3339)
			if err := deps.Store.Upsert(entry); err != nil {
				return err
			}
			if deps.Store.Active() == "" {
				_ = deps.Store.SetActive(prof)
			}
			fmt.Printf("Added %s server %q to profile %q (%d links total).\n", srv.Protocol, srv.Tag, prof, len(links))
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "profile name for share links (default: manual)")
	cmd.Flags().StringVar(&userAgent, "user-agent", "", "custom User-Agent for subscription fetches")
	return cmd
}
