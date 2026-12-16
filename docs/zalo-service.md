# Zalo Bot Service

The Zalo bot offers the same two features as the Telegram bot, in 1:1 chats and
in Zalo groups the bot has been added to:

1. **Chat assistant "Trợ lý Pink"** — answers every 1:1 message and every
   delivered group message (no wake word; see "Wake word and groups"),
   with clear-context commands and link reading.
2. **Vietnamese natural-language reminders** — create, `/reminders`, `/cancel <id>`
   and the reminder firing back into the same Zalo chat.

Reminder and chat logic is shared with Telegram. Each reminder stores its
`platform` (`telegram` | `zalo`) and `chat_id`; listing/cancelling is scoped to
platform + chat and firing is routed to the reminder's platform.

API reference: <https://bot.zaloplatforms.com/docs/call-api/> ·
[webhook](https://bot.zaloplatforms.com/docs/webhook/) ·
[sendMessage](https://bot.zaloplatforms.com/docs/apis/sendMessage/) ·
[groups](https://bot.zaloplatforms.com/docs/build-bot-interaction-with-group/)

## Configuration

| Env var | Config key | Default | Notes |
|---|---|---|---|
| `ZALO_ENABLED` | `zalo.enabled` | `false` | |
| `ZALO_BOT_TOKEN` | `zalo.bot_token` | `""` | Secret. Never commit it. |
| `ZALO_WEBHOOK_SECRET` | `zalo.webhook_secret` | `""` | 8–256 chars; the webhook is not mounted (and a log line says so) if shorter/longer |
| — | `zalo.webhook_path` | `/zalo-webhook` | |

`reminder.enabled` + `reminder.openai_api_key` (reminders) and `chat.enabled`
(assistant) apply to both platforms. The webhook HTTP server (`server.listen_addr`)
starts when either the Telegram or the Zalo webhook is configured. With no Zalo
config the app behaves exactly as before.

### AI provider for Zalo (optional)

Zalo chat replies **and** Zalo reminder parsing can run on an OpenAI-compatible
endpoint (`POST {base_url}/v1/chat/completions`, `Authorization: Bearer <key>`).
Telegram, news and the default reminder parser keep using Anthropic Claude.

| Env var | Config key | Default |
|---|---|---|
| `LLM_OPENAI_BASE_URL` | `llm_openai.base_url` | `""` (provider off) |
| `LLM_OPENAI_API_KEY` | `llm_openai.api_key` | `""` (secret) |
| `LLM_OPENAI_MODEL` | `llm_openai.model` | `gpt-6-sol` |

(If the server rejects `max_tokens`, the client retries once with `max_completion_tokens`.)


The provider is used only when both base URL and key are set. Otherwise Zalo
falls back to the Anthropic client (`chat.api_key`, else `reminder.openai_api_key`),
exactly like Telegram. Check the model list with `GET {base_url}/v1/models`.
If Telegram is not configured, `reminder.openai_api_key` is not required as long
as the provider above is set.

## Wake word and groups

- **1:1 chats:** the assistant answers **every** text message, no wake word
  needed (a wake word, if present, is stripped). Reminder commands/keywords
  ("nhắc tao…", `/reminders`, `/cancel`) keep priority over chat, and the
  context-clear command ("xóa ngữ cảnh", "clear", …) still works. (Telegram is
  unchanged: it still needs a wake word.)
- **Groups (Beta):** Zalo only delivers messages that @mention the bot or reply
  to one of its messages, so every delivered group message is already addressed
  to the bot. The assistant therefore answers **without** needing a wake word
  (a wake word, if present, is stripped). Reminder commands still take
  priority. This is implemented as a separate `HandleAddressed` path in the chat
  service; the Telegram trigger logic is untouched.
  **Mention stripping (groups only):** a leading `@<bot name>` is removed before
  reminder matching and chat. At startup the bot calls `getMe` and accepts
  `@display_name` or `@account_name` (case-insensitive); if `getMe` fails or the
  name does not match (or continues past the name, e.g. `@Pinky`), a single leading `@token` is removed. Up to 3 leading mentions are stripped (`@Lan @Bot nhắc tao …`). Mentions elsewhere in
  the text, and 1:1 or Telegram messages, are never touched. If Zalo ever starts delivering
  *all* group messages, the bot would answer every one of them; to restore
  wake-word behaviour in groups, make `dispatchZalo` in
  `main.go` pass `addressed=false` for `GROUP` chats.

**Link reading:** the Zalo chat assistant only fetches public http/https links
(loopback, private, link-local, CGNAT, multicast and unspecified addresses are
refused at dial time, including redirects). Telegram's link reader is unchanged.

### Reminders availability

Telegram reminders still require `reminder.openai_api_key` (unchanged). Zalo
reminders need either `llm_openai` (base URL + key) or that same Anthropic key
as fallback. With Telegram on, the Anthropic key empty and `llm_openai` set,
only Zalo reminders are active; Telegram reminders stay off exactly as before
(existing Telegram rows stay pending, untouched).

## Enabling in Dokploy

1. Set env vars: `ZALO_ENABLED=true`, `ZALO_BOT_TOKEN=<TOKEN>`, `ZALO_WEBHOOK_SECRET=<SECRET>`
   and optionally `LLM_OPENAI_BASE_URL`, `LLM_OPENAI_API_KEY`, `LLM_OPENAI_MODEL`
   (e.g. `openssl rand -hex 32`), then redeploy.
2. Register the webhook (Zalo sends a test request immediately and returns the
   result in `verification`):

```bash
curl -X POST "https://bot-api.zaloplatforms.com/bot<TOKEN>/setWebhook" \
  -H "Content-Type: application/json" \
  -d '{"url":"https://<your-domain>/zalo-webhook","secret_token":"<SECRET>"}'
```

3. Check with `getWebhookInfo` / `testWebhook`. Polling (`getUpdates`) and
   webhooks are mutually exclusive; `deleteWebhook` to go back to polling.

## Telegram vs Zalo gaps

| Feature | Telegram | Zalo | What we do |
|---|---|---|---|
| Reply to original message | `reply_to_message_id` | none | Plain message to the same chat |
| Markdown | optional `parse_mode`; the bot sends **plain text** (help/lunar `*bold*` markers show literally on both) | `parse_mode` markdown/html | Plain text, as on Telegram |
| Edit / delete message | yes | no | Not used by the bot |
| Inline buttons | yes | no | Not used by the bot |
| Typing indicator | `sendChatAction` | `sendChatAction` (`typing`) | Not used (bot didn't send one on Telegram) |
| Max text length | 4096 | 2000 chars | Long replies are split into several messages |
| Webhook auth header | `X-Telegram-Bot-Api-Secret-Token` | `X-Bot-Api-Secret-Token` | Constant-time compare |
| Message/update ids | numeric, `update_id` | string hex `message_id`, no update id | Duplicate deliveries dropped by `message_id` (in memory) |
| Groups | bot sees group messages (per privacy mode) | **Beta**: bot only receives messages that @mention it or reply to one of its messages | Wake word / reminder keyword must be inside such a message |
| User handle | `@username` | `display_name` only | Reminders mention the display name |
| Non-text | ignored | `message.image/sticker/voice/unsupported.received` | Ignored |
| Multi-chunk replies | single message | each 2000-char chunk is its own `sendMessage` | If chunk N fails, the reminder sweep retries the whole send, so earlier chunks may be re-sent (accepted) |
| Channel broadcasts (gold, news…) | yes | not in scope | Stay on Telegram |

## Accepted gaps

- **Multi-chunk resend:** a reply longer than 2000 characters is sent as several
  messages; if a later chunk fails, the reminder sweep retries the whole message
  and earlier chunks may be sent again.
- **No per-chat rate limit:** if Zalo ever delivered all group messages, the bot
  would answer all of them with no throttling (see "Wake word and groups").
- **Default model:** `llm_openai.model` defaults to `gpt-6-sol` (verified via `GET /v1/models` and a live completion on https://cpa.lowbit.link). Set `LLM_OPENAI_MODEL`
  explicitly to pin another one; there is no startup warning for the default.

## Webhook diagnostics

Every authenticated delivery logs one secret-free line (no text, no full ids):

```
zalo webhook: shape=wrapped keys=[ok,result] event="message.text.received" chat_type=PRIVATE text_len=5 is_bot=false chat=…4321 outcome=dispatched
zalo dispatch: result=chat chat_type=PRIVATE chat=…4321
```

`outcome` is `dispatched` or `dropped:<reason>` (`unknown_shape`, `event_not_text`,
`no_message`, `empty_text`, `no_chat_id`, `from_bot`, `duplicate`, `decode_error`).
For `shape=unknown` or an undocumented event name an extra `structure=` line shows
JSON keys with value types only. Both the documented `{ok,result:{...}}` shape and a
bare `{event_name,message}` are accepted; ids may be strings or numbers. Each
dispatch runs under a 90s context timeout (the LLM client
times out at 60s, leaving time for the busy reply). Optional fields (`date`, `is_bot`,
`text` type quirks) never cause a drop; logged keys/event/chat_type are quoted and capped.

## Pink tools (Zalo only)

When `llm_openai` is configured, the Zalo assistant answers through a bounded tool loop
(≤4 rounds, ≤3 calls per round, 15s per tool, 45s loop deadline, then a forced tool-less answer): `get_prices`, `lunar_date`,
`news_recent`, `web_search` (needs `news.serper_api_key`, independent of the news digest),
`fetch_url` (SSRF-guarded via netguard), `due_dates`, `reminder_create/list/cancel`
(scoped to the calling chat; create/cancel at most once per message, disabled once
`fetch_url`/`web_search` ran, and create requires reminder wording in the user's own text).
`note_save/list/search/get/update/delete` keep short notes per chat or group (see
[Notes](#notes)). Replies are sent with Zalo markdown. Each chat is limited to ~6 messages/minute (burst 3).
Telegram is unchanged. No new config keys.

### Notes

Users can ask Pink in natural Vietnamese to save, list, search, view, edit/append and delete notes
("lưu note: mật khẩu wifi là …", "xem note", "tìm note wifi", "thêm vào note mua sắm: trứng",
"xoá note 3"), and Pink searches the chat's notes when a question may be answered by one
("wifi nhà mình là gì?"). Zalo only; Telegram is unchanged.

- Scope: a note belongs to (platform, chat). The platform and chat come from the incoming message,
  never from model arguments; the tools have no chat/platform parameter. Ids are per-chat sequence
  numbers (`note 3` = the 3rd of this chat) and are never reused after a delete.
- Storage: `notes.db` in the same directory as `convo.db` (the data volume), created and migrated
  on start. It is a separate file so the convo retention prune never touches notes. Each note keeps
  title, body, author (id and name), created/updated times.
- Limits: body ≤ 4000 characters, title ≤ 100, ≤ 200 notes per chat, list/search ≤ 20 items with
  a ≤ 200-character snippet (`note_get` returns the full body). Search ignores case and diacritics.
- Guard: all note tools are private data like `reminder_*`/`due_dates`: disabled once the message
  is tainted, and running any of them sets `private_seen`, so a model-proposed `fetch_url` is
  refused afterwards; `web_search` is refused too (`private_seen`) so a model-written query cannot carry private data out.
  Writes also need wording in the user's own text, matched with Unicode-aware word boundaries
  (so "Huy", "theme" or "lưu ý" never count): `save` needs a note word (note, ghi chú, ghi nhớ, ghi lại, lưu, ...);
  `update` needs a note word, an edit verb (thêm, sửa, bổ sung, ...) and the id must be the number right after the note word (`note 2`, `ghi chú số 2`);
  `mode=replace` additionally needs replace wording (thay thế, thay bằng, ghi đè, sửa … thành) — otherwise it is refused and
  the body is never overwritten (no `prev_body` kept); `delete` needs `<xoá|huỷ|bỏ|delete> <note|ghi chú> [#]N` with
  the model's id equal to N. One delete and at most 3 writes per message; no bulk delete.
- Privacy: note titles and bodies are never logged, and tool-call recording stores `[redacted]` for
  `note_*` arguments and results. The admin UI has a read-only **Ghi chú** page; toggle the tools
  with `tools.notes` on the Bot page (default on).

### Images

An image message (1:1 always; in groups the ones Zalo delivers to the bot) is answered by Pink
in the same chat, never by the reminder regex service. The image is downloaded at dispatch via
`zalobot.FetchImage` (SSRF-guarded, 15s, ≤5 MB, jpeg/png/webp/gif by magic bytes) and sent to the
model as a `data:` URI. Question text = the caption; else the previous message in the chat if it
was sent within 2 minutes and looks like a question; else Pink describes the image and asks what
the user needs. Image turns allow tools with at most 2 rounds. History keeps only `[ảnh] <caption>`.
The image URL (beyond host) and bytes are never logged or stored. Log lines:
`chat image: kind=image bytes=… mime=… outcome=ok|fetch_error|too_large chat=…NNNN` plus
`chat usage: …`.

### Summary and accepted limits

- Tools: prices, lunar, news, web search, link reading, due dates, reminders (see above); replies use Zalo markdown.
- Rate limit: per chat ~6 messages/minute, burst 3; over-limit gets one polite notice per minute.
- Limits: base64 image > 7 MB is refused with a reply (no LLM call); history is in memory only
  (lost on restart, 10 messages per chat); `fetch_url` text goes through `r.jina.ai` first, with the
  direct fallback fetch SSRF-guarded; the Anthropic fallback (no `llm_openai`) has no tools or vision.

### Safety rules (tools)

- Tool output is wrapped as data (`<tool_result>`, closing tags neutralised case-insensitively).
- Once untrusted content enters a message (`fetch_url`, `web_search`, `news_recent`, or an image),
  `due_dates`, all `reminder_*` and all `note_*` tools are disabled for the rest of that message.
- `fetch_url` reads links the user sent or that `web_search` returned in the same message (query
  kept; history never counts). A bare host/path (`github.com/trending`) is normalised to `https://`.
  Rejected for every URL: non-http(s), userinfo, ports other than 80/443, IP-literal hosts (v4/v6,
  odd forms like `127.1`, `0x7f.1`), `localhost*`, `*.local/.internal/.lan/...` (netguard still
  applies at dial time).
- A *model-proposed* URL (anything else) is allowed only if **all** hold: the turn was untainted
  before the call (no `fetch_url`/`web_search`/`news_recent` yet, not an image turn); no private tool
  (`due_dates`, `reminder_*`, `note_*`) has run in the turn (else `reason=private_seen`); the host is on the
  allowlist (exact or subdomain; ASCII/non-IDN only); and the path has no `%`, ≤80 chars, ≤5 segments
  of `[A-Za-z0-9._~-]`. Query and fragment are stripped. Otherwise `outcome=blocked
  reason=url_not_allowed`. Default allowlist: github.com, wikipedia.org, news.ycombinator.com,
  vnexpress.net, tuoitre.vn, thanhnien.vn, dantri.com.vn, cafef.vn, coingecko.com, reuters.com,
  bbc.com, apnews.com. Separately from that list (so an override cannot drop them, and web_search tainting does not block them; their domains are NOT allowlisted), exactly three bank-rate pages are fetchable: `https://webgia.com/lai-suat/`, `https://24hmoney.vn/lai-suat-gui-ngan-hang`, `https://simplize.vn/lai-suat-ngan-hang` (fetched as the canonical https URL; still refused once private data is in the turn). A failed/unavailable web_search points the model at them. Never allowlist shared-hosting suffixes (github.io, blogspot.com, ...): anyone can register a subdomain there. Override (replaces the default) with `chat.fetch_allow_domains` / env
  `CHAT_FETCH_ALLOW_DOMAINS` (comma-separated).
- Reader output is condensed before the 12k cap: bare links/images dropped, list-item links kept as
  text unless the page has >40 of them (then they are menus and dropped), lines truncated at 600
  chars, and if <200 chars remain the raw text is used.
- Tool failures log `chat tool: name=… outcome=… reason=<tag>` (fixed tags such as
  `serper_status_400`, `invalid_url`, `url_not_allowed`, `fetch_failed`, `fetch_refused`,
  `tool_timeout`; never URLs, queries or keys). The user/model still only see a generic "tool failed".
- `web_search` needs the Serper key to have credits: while it is out ("Not enough credits",
  HTTP 400, logged as `reason=serper_status_400`) the tool fails until topped up; `fetch_url` of
  allowlisted pages works regardless.
- `web_search`: ≤3 per message and a per-process budget of 200/hour.
- `reminder_create` needs reminder wording in the user's own text; `reminder_cancel` needs cancel
  wording (huỷ/xoá/bỏ/cancel/dừng nhắc). Only one successful create/cancel per message; refused or
  invalid attempts do not count. Errors shown to the user are fixed Vietnamese messages.
- `due_dates` exposes private task data, so it is registered only for chats listed in
  `zalo.private_tool_chats` (env `ZALO_PRIVATE_TOOL_CHATS`, comma-separated chat ids). Empty = unavailable.
- Outbound fetches (link reading, images) only reach ports 80/443 on public addresses (netguard).
- Replies are sent on a fresh 10s context, so a slow/expired LLM turn still produces an answer.
