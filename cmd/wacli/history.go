package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/openclaw/wacli/internal/app"
	"github.com/openclaw/wacli/internal/out"
	"github.com/openclaw/wacli/internal/store"
	"github.com/spf13/cobra"
)

func newHistoryCmd(flags *rootFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "history",
		Short: "History coverage and backfill",
	}
	cmd.AddCommand(newHistoryCoverageCmd(flags))
	cmd.AddCommand(newHistoryFillCmd(flags))
	cmd.AddCommand(newHistoryBackfillCmd(flags))
	return cmd
}

func newHistoryCoverageCmd(flags *rootFlags) *cobra.Command {
	var chats []string
	var query string
	var kind string
	var limit int
	var includeBlocked bool
	var onlyActionable bool

	cmd := &cobra.Command{
		Use:   "coverage",
		Short: "Show local archive coverage by chat",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := withTimeout(cmd.Context(), flags)
			defer cancel()

			a, lk, err := newApp(ctx, flags, false, true)
			if err != nil {
				return err
			}
			defer closeApp(a, lk)

			coverage, err := a.DB().ListHistoryCoverage(store.ListHistoryCoverageParams{
				ChatJIDs:       chats,
				Query:          query,
				Kind:           kind,
				Limit:          limit,
				IncludeBlocked: includeBlocked,
				OnlyActionable: onlyActionable,
			})
			if err != nil {
				return err
			}
			if flags.asJSON {
				return out.WriteJSON(os.Stdout, map[string]any{"coverage": coverage})
			}
			return writeHistoryCoverageTable(os.Stdout, coverage, fullTableOutput(flags.fullOutput), false)
		},
	}
	cmd.Flags().StringSliceVar(&chats, "chat", nil, "chat JID to inspect (repeatable)")
	cmd.Flags().StringVar(&query, "query", "", "filter chats by local name or JID")
	cmd.Flags().StringVar(&kind, "kind", "", "chat kind filter (dm|group|broadcast|newsletter|unknown)")
	cmd.Flags().IntVar(&limit, "limit", 100, "limit rows")
	cmd.Flags().BoolVar(&includeBlocked, "include-blocked", false, "include chats without a local message anchor")
	cmd.Flags().BoolVar(&onlyActionable, "only-actionable", false, "show only chats with a local message anchor")
	return cmd
}

func newHistoryFillCmd(flags *rootFlags) *cobra.Command {
	var chats []string
	var query string
	var kind string
	var limit int
	var dryRun bool
	var since string
	var count int
	var requests int
	var wait time.Duration

	cmd := &cobra.Command{
		Use:   "fill",
		Short: "Backfill older history for several chats, one after another",
		Long: "Runs history backfill for every selected chat that has a local message to start from.\n" +
			"Select chats with --chat (repeatable), --query or --kind. --since stops each chat once its\n" +
			"history reaches that date (YYYY-MM-DD, or 90d, 6m, 3y back from now). The phone must stay\n" +
			"online. --dry-run only lists the chats it would fill, without connecting.",
		RunE: func(cmd *cobra.Command, args []string) error {
			sinceTime, err := parseHistorySince(since, time.Now())
			if err != nil {
				return err
			}
			if !dryRun {
				if len(chats) == 0 && strings.TrimSpace(query) == "" && strings.TrimSpace(kind) == "" {
					return fmt.Errorf("invalid argument: pick the chats to fill with --chat, --query or --kind (or preview with --dry-run)")
				}
				if err := flags.requireWritable(); err != nil {
					return err
				}
			}

			selected, coverage, err := loadHistoryFillPlan(cmd, flags, store.ListHistoryCoverageParams{
				ChatJIDs:       chats,
				Query:          query,
				Kind:           kind,
				Limit:          limit,
				IncludeBlocked: true,
			})
			if err != nil {
				return err
			}
			if dryRun {
				if flags.asJSON {
					return out.WriteJSON(os.Stdout, map[string]any{
						"selected": selected,
						"coverage": coverage,
					})
				}
				fmt.Fprintf(os.Stdout, "Selected %d chats for fill dry run.\n", len(selected))
				return writeHistoryCoverageTable(os.Stdout, coverage, fullTableOutput(flags.fullOutput), true)
			}
			if len(selected) == 0 {
				return fmt.Errorf("no selected chat has a local message to start from; run `wacli sync` first or check `wacli history coverage --include-blocked`")
			}

			ctx, stop := signalContextWithEvents(out.NewEventWriter(os.Stderr, flags.events))
			defer stop()

			results := runHistoryFill(ctx, selected, func(ctx context.Context, chat string) (app.BackfillResult, error) {
				a, lk, err := newApp(ctx, flags, true, false)
				if err != nil {
					return app.BackfillResult{}, err
				}
				defer closeApp(a, lk)
				return a.BackfillHistory(ctx, app.BackfillOptions{
					ChatJID:        chat,
					Count:          count,
					Requests:       requests,
					WaitPerRequest: wait,
					Since:          sinceTime,
				})
			}, func(i int, c store.HistoryCoverage) {
				if !flags.asJSON {
					fmt.Fprintf(os.Stderr, "[%d/%d] %s\n", i+1, len(selected), historyChatLabel(c))
				}
			})

			failed := 0
			for _, r := range results {
				if r.Error != "" {
					failed++
				}
			}
			if flags.asJSON {
				if err := out.WriteJSON(os.Stdout, map[string]any{"results": results, "failed": failed}); err != nil {
					return err
				}
			} else {
				writeHistoryFillTable(os.Stdout, results, fullTableOutput(flags.fullOutput))
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if failed > 0 && failed == len(results) {
				return fmt.Errorf("history fill failed for every chat (%d)", failed)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show which chats would be selected without connecting")
	cmd.Flags().StringSliceVar(&chats, "chat", nil, "chat JID to fill (repeatable)")
	cmd.Flags().StringVar(&query, "query", "", "filter chats by local name or JID")
	cmd.Flags().StringVar(&kind, "kind", "", "chat kind filter (dm|group|broadcast|newsletter|unknown)")
	cmd.Flags().IntVar(&limit, "limit", 100, "limit rows")
	cmd.Flags().StringVar(&since, "since", "", "stop each chat once its history reaches this date: YYYY-MM-DD, or 90d, 6m, 3y back from now")
	cmd.Flags().IntVar(&count, "count", app.MaxBackfillCount, "messages to request per on-demand sync")
	cmd.Flags().IntVar(&requests, "requests", app.MaxBackfillRequests, "history batches to request per chat")
	cmd.Flags().DurationVar(&wait, "wait", 60*time.Second, "time to wait for an on-demand response per request")
	return cmd
}

// historyFillResult is one chat's outcome in `history fill`.
type historyFillResult struct {
	ChatJID       string    `json:"chat_jid"`
	Name          string    `json:"name,omitempty"`
	OldestBefore  time.Time `json:"oldest_before,omitempty"`
	OldestAfter   time.Time `json:"oldest_after,omitempty"`
	RequestsSent  int       `json:"requests_sent"`
	MessagesAdded int64     `json:"messages_added"`
	StopReason    string    `json:"stop_reason,omitempty"`
	Error         string    `json:"error,omitempty"`
}

func loadHistoryFillPlan(cmd *cobra.Command, flags *rootFlags, params store.ListHistoryCoverageParams) ([]store.HistoryCoverage, []store.HistoryCoverage, error) {
	ctx, cancel := withTimeout(cmd.Context(), flags)
	defer cancel()
	a, lk, err := newApp(ctx, flags, false, true)
	if err != nil {
		return nil, nil, err
	}
	defer closeApp(a, lk)
	coverage, err := a.DB().ListHistoryCoverage(params)
	if err != nil {
		return nil, nil, err
	}
	return historyFillCandidates(coverage), coverage, nil
}

// runHistoryFill backfills the chats one by one. A chat that fails does not
// stop the others; cancellation does.
func runHistoryFill(ctx context.Context, chats []store.HistoryCoverage, backfill func(context.Context, string) (app.BackfillResult, error), progress func(int, store.HistoryCoverage)) []historyFillResult {
	results := make([]historyFillResult, 0, len(chats))
	for i, c := range chats {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(i, c)
		}
		r := historyFillResult{ChatJID: c.ChatJID, Name: c.Name, OldestBefore: c.OldestTS}
		res, err := backfill(ctx, c.ChatJID)
		if err != nil {
			r.Error = err.Error()
		}
		r.RequestsSent = res.RequestsSent
		r.MessagesAdded = res.MessagesAdded
		r.StopReason = res.StopReason
		r.OldestAfter = res.OldestTS
		if r.OldestAfter.IsZero() {
			r.OldestAfter = c.OldestTS
		}
		results = append(results, r)
	}
	return results
}

func historyChatLabel(c store.HistoryCoverage) string {
	if strings.TrimSpace(c.Name) == "" {
		return c.ChatJID
	}
	return c.Name + " (" + c.ChatJID + ")"
}

func writeHistoryFillTable(dst io.Writer, results []historyFillResult, fullOutput bool) {
	w := newTableWriter(dst)
	fmt.Fprintln(w, "CHAT\tOLDEST BEFORE\tOLDEST NOW\tADDED\tSTOPPED\tERROR")
	for _, r := range results {
		name := r.Name
		if strings.TrimSpace(name) == "" {
			name = r.ChatJID
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\n",
			tableCell(name, 32, fullOutput),
			formatHistoryDate(r.OldestBefore),
			formatHistoryDate(r.OldestAfter),
			r.MessagesAdded,
			r.StopReason,
			tableCell(r.Error, 48, fullOutput),
		)
	}
	_ = w.Flush()
}

// parseHistorySince reads --since: a date (YYYY-MM-DD, local time) or a span
// back from now (90d, 6m, 3y). Empty means no bound.
func parseHistorySince(v string, now time.Time) (time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return time.Time{}, nil
	}
	if t, err := time.ParseInLocation("2006-01-02", v, time.Local); err == nil {
		return t, nil
	}
	bad := fmt.Errorf("invalid argument %q for \"--since\" flag: want YYYY-MM-DD or a span like 90d, 6m, 3y", v)
	if len(v) < 2 {
		return time.Time{}, bad
	}
	n, err := strconv.Atoi(v[:len(v)-1])
	if err != nil || n <= 0 || n > 100*366 {
		return time.Time{}, bad
	}
	switch v[len(v)-1] {
	case 'd':
		return now.AddDate(0, 0, -n), nil
	case 'm':
		return now.AddDate(0, -n, 0), nil
	case 'y':
		return now.AddDate(-n, 0, 0), nil
	}
	return time.Time{}, bad
}

func newHistoryBackfillCmd(flags *rootFlags) *cobra.Command {
	var chat string
	var count int
	var requests int
	var wait time.Duration
	var idleExit time.Duration
	var since string

	cmd := &cobra.Command{
		Use:   "backfill",
		Short: "Request older messages for a chat from your primary device (on-demand history sync)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if chat == "" {
				return fmt.Errorf("--chat is required")
			}
			sinceTime, err := parseHistorySince(since, time.Now())
			if err != nil {
				return err
			}
			if err := flags.requireWritable(); err != nil {
				return err
			}

			ctx, stop := signalContextWithEvents(out.NewEventWriter(os.Stderr, flags.events))
			defer stop()

			a, lk, err := newApp(ctx, flags, true, false)
			if err != nil {
				return err
			}
			defer closeApp(a, lk)

			res, err := a.BackfillHistory(ctx, app.BackfillOptions{
				ChatJID:        chat,
				Count:          count,
				Requests:       requests,
				WaitPerRequest: wait,
				IdleExit:       idleExit,
				Since:          sinceTime,
			})
			if err != nil {
				return err
			}

			if flags.asJSON {
				return out.WriteJSON(os.Stdout, map[string]any{
					"chat":            res.ChatJID,
					"requests_sent":   res.RequestsSent,
					"responses_seen":  res.ResponsesSeen,
					"messages_added":  res.MessagesAdded,
					"messages_synced": res.MessagesSynced,
					"stop_reason":     res.StopReason,
				})
			}

			fmt.Fprintf(os.Stdout, "Backfill complete for %s. Added %d messages (%d requests).\n", res.ChatJID, res.MessagesAdded, res.RequestsSent)
			return nil
		},
	}

	cmd.Flags().StringVar(&chat, "chat", "", "chat JID")
	cmd.Flags().IntVar(&count, "count", app.DefaultBackfillCount, "number of messages to request per on-demand sync")
	cmd.Flags().IntVar(&requests, "requests", app.DefaultBackfillRequests, "number of history batches to request (each may retry once after a timeout)")
	cmd.Flags().DurationVar(&wait, "wait", 60*time.Second, "time to wait for an on-demand response per request")
	cmd.Flags().DurationVar(&idleExit, "idle-exit", 5*time.Second, "exit after being idle (after backfill requests)")
	cmd.Flags().StringVar(&since, "since", "", "stop once the chat's history reaches this date: YYYY-MM-DD, or 90d, 6m, 3y back from now")
	return cmd
}

func historyFillCandidates(coverage []store.HistoryCoverage) []store.HistoryCoverage {
	out := make([]store.HistoryCoverage, 0, len(coverage))
	for _, c := range coverage {
		if c.Status == store.HistoryCoverageStatusReady {
			out = append(out, c)
		}
	}
	return out
}

func writeHistoryCoverageTable(dst io.Writer, coverage []store.HistoryCoverage, fullOutput, includeSelected bool) error {
	w := newTableWriter(dst)
	if includeSelected {
		fmt.Fprintln(w, "SELECTED\tCHAT\tKIND\tMESSAGES\tOLDEST\tNEWEST\tSTATUS\tDETAIL")
	} else {
		fmt.Fprintln(w, "CHAT\tKIND\tMESSAGES\tOLDEST\tNEWEST\tSTATUS\tDETAIL")
	}
	for _, c := range coverage {
		name := c.Name
		if strings.TrimSpace(name) == "" {
			name = c.ChatJID
		}
		detail := historyCoverageDetail(c)
		selected := ""
		if includeSelected {
			if c.Status == store.HistoryCoverageStatusReady {
				selected = "yes"
			} else {
				selected = "no"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\t%s\t%s\t%s\n",
				selected,
				tableCell(name, 32, fullOutput),
				c.Kind,
				c.MessageCount,
				formatHistoryDate(c.OldestTS),
				formatHistoryDate(c.NewestTS),
				c.Status,
				tableCell(detail, 36, fullOutput),
			)
			continue
		}
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\t%s\t%s\n",
			tableCell(name, 32, fullOutput),
			c.Kind,
			c.MessageCount,
			formatHistoryDate(c.OldestTS),
			formatHistoryDate(c.NewestTS),
			c.Status,
			tableCell(detail, 36, fullOutput),
		)
	}
	_ = w.Flush()
	return nil
}

func historyCoverageDetail(c store.HistoryCoverage) string {
	if c.BlockedReason != "" {
		return c.BlockedReason
	}
	return c.ChatJID
}

func formatHistoryDate(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02")
}
