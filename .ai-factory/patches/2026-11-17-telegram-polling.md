# Telegram webhook timeouts require an outbound receiving path

**Date:** 2026-11-17
**Files:** internal/bootstrap/telegram*, worker.go, config_telegram.go; internal/integration/telegram; internal/account/app/telegram_bot.go; deploy/app/configure-telegram.py and diagnostics
**Severity:** medium

## Problem

The dev cabinet generated a valid Telegram connection link, but pressing Start
did not connect the account or produce a bot reply.

## Root Cause

Private server diagnostics showed five pending Telegram updates, a webhook
delivery timeout, zero received Telegram events and zero recipients. The previous
release verified Bot API access through Xray and a signed callback originating on
the server; this did not prove inbound reachability from Telegram itself. The
handler also had no success, invalid-link or bare-start replies.

## Solution

Add explicit webhook/polling receiving modes and configure the deployed bots to
poll through the existing isolated Telegram HTTP transport. A dedicated PostgreSQL
session advisory lock elects one receiver across release slots without taking a
connection from the application pool. Delete the webhook without discarding
pending updates. Advance the Telegram offset only after the event and processing
job are durable; use update_id deduplication for restart redelivery. Keep original
message text and bearer tokens out of persistent payloads and logs.

Return an actual binding result, including safe retries for the same active
recipient. Send success, invalid-link and bare-start instructions through the
existing worker delivery adapter. Add [FIX] lifecycle logs without credentials.

Local regression tests cover offset storage failure, duplicate polling delivery,
real database binding, reply retry, bare start, expired/replaced links, single
receiver election and leadership release. Six environment-editor tests, env
template validation, actionlint and go vet passed before release.

Deployment `44024519941` of commit `c2cb6bc7` passed the complete race test
suite and release rehearsals. Live read-only diagnostics `44026512950` showed
polling enabled, no active webhook, zero pending updates, no provider delivery
error and five processed Telegram events. All original challenges had expired
during the outage, so a new user-created link is required; no expired link was
extended or bound manually.

## Prevention

- A local authenticated callback probe does not establish provider-origin reachability.
- Check pending_update_count, sanitized last_error category and actual durable inbound events.
- Keep inbound acknowledgement separate from worker completion, and never discard pending updates during mode changes.
- A long-lived database leader lock must use a separate session to avoid exhausting the application pool.
- Report successful linking only when the current recipient is confirmed; nil errors can also mean rejected or expired links.
- Never extend expired bearer links to compensate for a transport outage. Ask for a fresh cabinet-generated link.

## Tags

`telegram` `proxy` `polling` `webhook` `idempotency` `notifications`
