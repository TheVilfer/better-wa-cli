package app

import (
	"context"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func TestBackfillHistoryStopsAtSince(t *testing.T) {
	a, f, chat, base := newBackfillRetryTest(t, "first")
	var calls int
	f.onDemandHistory = func(info types.MessageInfo, count int) *events.HistorySync {
		calls++
		// Each batch reaches 40 days further back.
		return backfillTestResponse(chat, info.ID+"-older", info.Timestamp.Add(-40*24*time.Hour))
	}
	opts := backfillRetryOptions(chat)
	opts.Requests = 10
	opts.WaitPerRequest = time.Second
	opts.Since = base.Add(-100 * 24 * time.Hour)
	res, err := a.BackfillHistory(context.Background(), opts)
	if err != nil {
		t.Fatalf("BackfillHistory: %v", err)
	}
	// 0, -40, -80 days are after the bound; -120 days is past it.
	if calls != 3 || res.StopReason != "since_reached" {
		t.Fatalf("calls = %d, result = %+v", calls, res)
	}
	if want := base.Add(-120 * 24 * time.Hour); !res.OldestTS.Equal(want) {
		t.Fatalf("oldest = %s, want %s", res.OldestTS, want)
	}
}

func TestBackfillHistorySinceAlreadyReachedSendsNothing(t *testing.T) {
	a, f, chat, base := newBackfillRetryTest(t, "first")
	f.onDemandHistory = func(types.MessageInfo, int) *events.HistorySync {
		t.Fatal("requested history the store already has")
		return nil
	}
	opts := backfillRetryOptions(chat)
	opts.Since = base
	res, err := a.BackfillHistory(context.Background(), opts)
	if err != nil || res.RequestsSent != 0 || res.StopReason != "since_reached" {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
}
