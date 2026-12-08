# history

Read when: trying to fetch older messages for a known chat.

`wacli history` inspects local archive coverage and can send on-demand history sync requests to the primary device. Backfill is best-effort and depends on the phone being online and WhatsApp returning older messages.

## Commands

```bash
wacli history coverage [--query TEXT] [--kind KIND] [--include-blocked] [--only-actionable]
wacli history fill (--chat JID… | --query TEXT | --kind KIND) [--since DATE|SPAN] [--count 500] [--requests 100] [--wait 1m] [--limit 100] [--dry-run]
wacli history backfill --chat JID [--count 50] [--requests N] [--since DATE|SPAN] [--wait 1m] [--idle-exit 5s] [--events]
```

## Coverage and planning

- `history coverage` reads only the local `wacli.db` store.
- `ready` chats have at least one local message, so `history backfill` has an anchor.
- `blocked` / `no_local_anchor` chats have no local message yet; run `wacli sync` first.
- `history fill --dry-run` lists matching ready chats that `history fill` would select. It does not connect to WhatsApp or write state.

## Fill several chats

- `history fill` runs `history backfill` for each selected ready chat, one after another, with a fresh connection per chat. Select chats with `--chat` (repeatable), `--query` or `--kind`; without any selection it refuses to run, so it never walks the whole store by accident.
- Its defaults ask for the most a run allows: `--count 500` messages per request and `--requests 100` per chat.
- `--since` takes a date (`YYYY-MM-DD`, local time) or a span back from now (`90d`, `6m`, `3y`). A chat stops once its oldest local message is at or before that time; a chat that already reaches it sends no request. `history backfill` takes the same flag.
- A chat that fails is reported and the next one runs; the command fails only when every chat failed or it was cancelled.
- `--json` returns `results` (per chat: `chat_jid`, `name`, `oldest_before`, `oldest_after`, `requests_sent`, `messages_added`, `stop_reason`, `error`) and `failed`. `stop_reason` is `since_reached`, `start_of_history_reached`, `no_older_messages_added` or `no_messages_returned`, or empty when the chat used every request. The table output shows the same, with progress on stderr.

## Limits

- `--count` defaults to 50 and must be at most 500.
- `--requests` defaults to 1 and must be at most 100. Each requested batch may retry the other verified identity and one later anchor after timeouts.
- Requests are per chat.
- The anchor starts at the oldest locally stored message in that chat. If the phone does not answer within `--wait`, backfill retries once using the next chronological local message (timestamp, then row ID). No message IDs or content types are filtered out, and no local rows are deleted.
- A phone-number JID and its verified mapped LID refer to the same local chat. Backfill uses the phone JID for local anchors and results, requests history with the corresponding LID when available, and accepts responses under either identity. The primary device answers some 1:1 chats only by LID and others only by phone number (#444), so an unanswered request is retried for the same anchor with the other identity, and the identity of a successful attempt is preferred for later batches. Responses do not identify the triggering request, so a late reply may temporarily favor the other identity; the bounded fallback remains available on every batch. A `backfill_identity_retry` warning reports the switch. Unmapped JIDs and groups retain their original identity.
- Each attempt gets its own `--wait`; a batch can therefore wait up to twice that duration for responses, or four times for a mapped 1:1 chat whose identities are both silent (two identities for each of two anchors). If there is no next anchor, or the retry also times out, backfill stops with an error naming the unanswered anchor. Transport errors and cancellation are not retried.
- A successful retry must add history older than the original local anchor to continue to another batch. Returning only already-stored messages stops backfill normally.
- Backfill evaluates progress after the history response has been processed into the local store, including asynchronously delivered responses.
- Automatic initial history-sync blob downloads are disabled during backfill; only on-demand responses are processed.
- `--events` emits NDJSON request/response/stop lifecycle events on stderr. Requests include `anchor_msg_id` and `request_chat_jid` (the identity sent to the phone), and a `warning` with code `backfill_anchor_retry` identifies the unanswered anchor and its replacement. Human output reports the same retry on stderr. The result's request count includes retry attempts.

## Examples

```bash
wacli history coverage --include-blocked
wacli history coverage --query family --only-actionable
wacli history fill --dry-run --kind group --limit 20
wacli history fill --chat 1234567890@s.whatsapp.net --chat 123456789@g.us --since 3y
wacli history fill --query family --since 2023-01-01 --json
wacli history backfill --chat 1234567890@s.whatsapp.net --requests 10 --count 50
wacli history backfill --chat 123456789@g.us --requests 3 --wait 90s
```
