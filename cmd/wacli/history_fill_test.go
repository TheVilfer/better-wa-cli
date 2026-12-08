package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openclaw/wacli/internal/app"
	"github.com/openclaw/wacli/internal/store"
)

func TestParseHistorySince(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		in   string
		want time.Time
	}{
		{"", time.Time{}},
		{"2023-01-02", time.Date(2023, 1, 2, 0, 0, 0, 0, time.Local)},
		{"90d", now.AddDate(0, 0, -90)},
		{"6m", now.AddDate(0, -6, 0)},
		{"3y", now.AddDate(-3, 0, 0)},
	} {
		got, err := parseHistorySince(tc.in, now)
		if err != nil || !got.Equal(tc.want) {
			t.Errorf("%q: got %s, %v; want %s", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"y", "3w", "-3y", "0d", "2023-13-01", "soon"} {
		_, err := parseHistorySince(bad, now)
		if err == nil {
			t.Errorf("%q accepted", bad)
			continue
		}
		if ce := classifyError(err); ce.Code != "usage" {
			t.Errorf("%q: error code %q", bad, ce.Code)
		}
	}
}

func TestRunHistoryFillKeepsGoingAfterAFailure(t *testing.T) {
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	older := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)
	chats := []store.HistoryCoverage{
		{ChatJID: "1@s.whatsapp.net", Name: "One", OldestTS: old},
		{ChatJID: "2@s.whatsapp.net", OldestTS: old},
		{ChatJID: "3@s.whatsapp.net", OldestTS: old},
	}
	var seen []string
	results := runHistoryFill(context.Background(), chats, func(_ context.Context, chat string) (app.BackfillResult, error) {
		seen = append(seen, chat)
		if chat == "2@s.whatsapp.net" {
			return app.BackfillResult{}, errors.New("timed out")
		}
		return app.BackfillResult{ChatJID: chat, RequestsSent: 4, MessagesAdded: 900, OldestTS: older, StopReason: "since_reached"}, nil
	}, nil)
	if len(seen) != 3 || len(results) != 3 {
		t.Fatalf("seen %v, results %+v", seen, results)
	}
	if r := results[0]; r.Name != "One" || !r.OldestBefore.Equal(old) || !r.OldestAfter.Equal(older) || r.MessagesAdded != 900 || r.StopReason != "since_reached" {
		t.Fatalf("first result %+v", r)
	}
	if r := results[1]; r.Error != "timed out" || !r.OldestAfter.Equal(old) {
		t.Fatalf("failed result %+v", r)
	}
}

func TestRunHistoryFillStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	chats := []store.HistoryCoverage{{ChatJID: "1@s.whatsapp.net"}, {ChatJID: "2@s.whatsapp.net"}}
	calls := 0
	runHistoryFill(ctx, chats, func(context.Context, string) (app.BackfillResult, error) {
		calls++
		cancel()
		return app.BackfillResult{}, context.Canceled
	}, nil)
	if calls != 1 {
		t.Fatalf("calls after cancel = %d", calls)
	}
}

func TestHistoryFillNeedsAChatSelection(t *testing.T) {
	cmd := newHistoryFillCmd(&rootFlags{})
	cmd.SetArgs([]string{})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("history fill ran without a chat selection")
	}
	if ce := classifyError(err); ce.Code != "usage" {
		t.Fatalf("error code %q for %v", ce.Code, err)
	}
}
