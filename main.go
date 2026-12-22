package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"everything-you-need/m/services/admin"
	"everything-you-need/m/services/botconfig"
	"everything-you-need/m/services/chat"
	"everything-you-need/m/services/config"
	"everything-you-need/m/services/convo"
	"everything-you-need/m/services/duedate"
	jobscheduler "everything-you-need/m/services/job-scheduler"
	"everything-you-need/m/services/llm"
	"everything-you-need/m/services/memory"
	"everything-you-need/m/services/news"
	"everything-you-need/m/services/note"
	pricetracker "everything-you-need/m/services/price-tracker"
	"everything-you-need/m/services/reminder"
	telebot "everything-you-need/m/services/tele-bot"
	zalobot "everything-you-need/m/services/zalo-bot"
)

func main() {
	cfg := config.ConfigMod.Resolve()

	log.Printf("=== %s ===\n", cfg.App.Name)
	log.Printf("Environment: %s\n", cfg.App.Environment)
	log.Printf("\n")

	priceService := pricetracker.PriceTrackerServiceMod.Resolve()
	teleService := telebot.TeleBotServiceMod.Resolve()
	zaloService := zalobot.ZaloBotServiceMod.Resolve()

	zaloCompleter := buildZaloCompleter(cfg)
	reminderService, reminderStore := buildReminderService(cfg, teleService, zaloService, zaloCompleter)
	if reminderStore != nil {
		defer reminderStore.Close()
	}

	newsService, newsStore := buildNewsService(cfg, teleService)
	if newsStore != nil {
		defer newsStore.Close()
	}

	dueDateService := buildDueDateService(cfg)
	var convoStore *convo.Store
	var noteStore *note.Store
	var memoryStore *memory.Store // per-user memory; nil = off. T2/T3 pass this on, see main_memory.go
	var teleChat, zaloChat *chat.Service
	if teleService != nil {
		teleChat = buildChatService(cfg, teleService, nil, false)
		if teleChat != nil {
			teleChat.WithReactions(cfg.Telegram.Reactions)
		}
	}
	if zaloService != nil {
		convoStore = buildConvoStore(cfg)
		var zl *zaloLive
		if bp := buildBotConfig(cfg, convoStore); bp != nil {
			zl = &zaloLive{prov: bp}
		}
		chatCompleter := zaloCompleter
		if chatCompleter == nil && zl != nil {
			chatCompleter = zl.bootCompleter() // LLM saved in the admin UI before this start
		}
		zaloChat = buildChatService(cfg, zaloService, chatCompleter, true)
		if zaloChat != nil && zl != nil {
			zaloChat.WithLive(zl.source)
		}
		var zaloRem *reminder.Service
		if _, zOn := reminderPlatforms(cfg, teleService != nil, true, zaloCompleter != nil); zOn {
			zaloRem = reminderService
		}
		zaloTools := buildZaloTools(cfg, priceService, newsStore, dueDateService, zaloRem)
		if noteStore = buildNoteStore(cfg); noteStore != nil { // Zalo only; Telegram has no tool path
			defer noteStore.Close()
			zaloTools.Notes = noteStore
		}
		if memoryStore = buildMemoryStore(cfg); memoryStore != nil { // Zalo only; Telegram unchanged
			defer memoryStore.Close()
			zaloTools.Memory = memoryStore
		}
		if convoStore != nil {
			defer convoStore.Close()
			zaloTools.Recorder = convoStore
			zaloTools.Model = zaloModel(cfg, chatCompleter)
		}
		enableZaloTools(zaloChat, chatCompleter, zaloTools)
	}

	scheduler := jobscheduler.NewJobScheduler()
	registerJobs(scheduler, priceService, teleService, reminderService, newsService, dueDateService, cfg, sharedFearGreed())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startMemoryPrune(ctx, memoryStore, memoryPruneEvery)

	teleOn, zaloOn := reminderPlatforms(cfg, teleService != nil, zaloService != nil, zaloCompleter != nil)
	var teleSvc, zaloSvc *reminder.Service
	if teleOn {
		teleSvc = reminderService
	}
	if zaloOn {
		zaloSvc = reminderService
	}
	webhookServer := startWebhookServer(cfg, teleSvc, teleService, teleChat, zaloSvc, zaloService, zaloChat, adminMount(cfg, convoStore, noteStore, memoryStore))

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	scheduler.Start(ctx)

	log.Printf("\n🚀 Job scheduler started. Press Ctrl+C to stop.")

	<-sigChan
	log.Printf("\n📴 Shutting down...")

	if webhookServer != nil {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = webhookServer.Shutdown(shutdownCtx)
		shutdownCancel()
	}
	// No new messages arrive now: let queued memory extractions finish (bounded) before
	// the deferred closes of the convo and memory stores run.
	drainCtx, drainCancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := zaloChat.ShutdownMemory(drainCtx); err != nil {
		log.Printf("memory extraction drain: %v", err)
	}
	drainCancel()
	scheduler.Stop()
	cancel()

	log.Printf("✅ Shutdown complete")
}

func buildReminderService(cfg *config.Config, teleService *telebot.TeleBotService, zaloService *zalobot.ZaloBotService, zaloLLM llm.Completer) (*reminder.Service, *reminder.Store) {
	if !cfg.Reminder.Enabled {
		log.Printf("Reminder service disabled in config")
		return nil, nil
	}
	teleOn, zaloOn := reminderPlatforms(cfg, teleService != nil, zaloService != nil, zaloLLM != nil)
	if !teleOn && !zaloOn {
		log.Printf("Reminder service disabled: no platform has a bot and an LLM key (telegram needs reminder.openai_api_key; zalo needs llm_openai or reminder.openai_api_key)")
		return nil, nil
	}

	store, err := reminder.OpenStore(cfg.Reminder.DBPath)
	if err != nil {
		log.Printf("Reminder store open failed: %v (reminder service disabled)", err)
		return nil, nil
	}

	var teleSender, zaloSender reminder.Sender // stay nil interfaces when unconfigured
	if teleOn {                                // no Telegram sender => Telegram reminders stay off, exactly as before
		teleSender = teleService
	}
	if zaloOn {
		zaloSender = zaloService
	}
	svc := newReminderService(cfg, store, teleSender, zaloSender, zaloLLM)
	if teleOn {
		log.Printf("Reminder service: telegram parser model=%s", cfg.Reminder.OpenAIModel)
	}
	if zaloOn {
		if zaloLLM != nil {
			log.Printf("Reminder service: zalo parser uses OpenAI-compatible provider (model=%s)", cfg.LLMOpenAI.Model)
		} else {
			log.Printf("Reminder service: zalo parser falls back to Anthropic (model=%s)", cfg.Reminder.OpenAIModel)
		}
	}
	log.Printf("Reminder service initialized (db=%s)", cfg.Reminder.DBPath)
	return svc, store
}

// reminderPlatforms says which platforms get reminders. Telegram keeps its
// historical requirement (reminder.openai_api_key); Zalo needs either its own
// OpenAI-compatible provider or that same Anthropic key as fallback.
func reminderPlatforms(cfg *config.Config, haveTele, haveZalo, haveZaloLLM bool) (teleOn, zaloOn bool) {
	hasKey := cfg.Reminder.OpenAIAPIKey != ""
	return haveTele && hasKey, haveZalo && (haveZaloLLM || hasKey)
}

// newReminderService wires the Telegram path (Anthropic parser, default) and the
// optional Zalo path (own sender; own parser when an OpenAI-compatible provider is set).
func newReminderService(cfg *config.Config, store *reminder.Store, tele, zalo reminder.Sender, zaloLLM llm.Completer) *reminder.Service {
	parser := reminder.NewOpenAIParser(cfg.Reminder.OpenAIAPIKey, cfg.Reminder.OpenAIModel, 0)
	svc := reminder.NewService(store, parser, tele, time.Now)
	if zalo != nil {
		svc.WithSender(reminder.PlatformZalo, zalo)
		if zaloLLM != nil {
			svc.WithParser(reminder.PlatformZalo, reminder.NewLLMParser(zaloLLM))
		}
	}
	return svc
}

func buildNewsService(cfg *config.Config, teleService *telebot.TeleBotService) (*news.Service, *news.Store) {
	if !cfg.News.Enabled {
		log.Printf("News service disabled in config")
		return nil, nil
	}
	if teleService == nil || cfg.Telegram.ChannelID == "" {
		log.Printf("News service disabled: telegram service or channel not available")
		return nil, nil
	}

	apiKey := cfg.News.OpenAIAPIKey
	if apiKey == "" {
		apiKey = cfg.Reminder.OpenAIAPIKey // reuse the reminder bot's key
	}
	if apiKey == "" {
		log.Printf("News service disabled: no openai api key (news.openai_api_key / reminder.openai_api_key empty)")
		return nil, nil
	}

	store, err := news.OpenStore(cfg.News.DBPath)
	if err != nil {
		log.Printf("News store open failed: %v (news service disabled)", err)
		return nil, nil
	}

	ranker := news.NewRanker(apiKey, cfg.News.OpenAIModel, 0)
	var searcher *news.Searcher
	if cfg.News.SerperAPIKey != "" && len(cfg.News.SearchQueries) > 0 {
		searcher = news.NewSearcher(cfg.News.SerperAPIKey, cfg.News.SearchQueries)
		log.Printf("News searcher initialized (serper, queries=%d)", len(cfg.News.SearchQueries))
	}
	svc := news.NewService(store, ranker, searcher, cfg.News.Feeds, cfg.News.MaxItems, cfg.News.WindowHours, cfg.News.DedupDays, time.Now)
	log.Printf("News service initialized (db=%s, feeds=%d, model=%s)", cfg.News.DBPath, len(cfg.News.Feeds), cfg.News.OpenAIModel)
	return svc, store
}

func buildDueDateService(cfg *config.Config) *duedate.Service {
	if !cfg.DueDate.Enabled {
		log.Printf("Due-date reminder service disabled in config")
		return nil
	}
	if cfg.DueDate.CSVURL == "" {
		log.Printf("Due-date reminder service disabled: duedate.csv_url is empty")
		return nil
	}
	log.Printf("Due-date reminder service initialized (state=%s)", cfg.DueDate.StatePath)
	return duedate.NewService(cfg.DueDate.CSVURL, cfg.DueDate.StatePath, time.Now)
}

// buildZaloCompleter returns the OpenAI-compatible LLM used for Zalo, or nil
// when it is not configured (Zalo then falls back to the Anthropic client).
func buildZaloCompleter(cfg *config.Config) llm.Completer {
	c := cfg.LLMOpenAI
	if c.BaseURL == "" || c.APIKey == "" {
		return nil
	}
	log.Printf("Zalo LLM: OpenAI-compatible provider (model=%s)", c.Model)
	return llm.NewOpenAIClient(c.BaseURL, c.APIKey, c.Model, 0)
}

// buildChatService builds one chat assistant bound to one platform's sender
// (history is kept per assistant, so platforms never share context).
func buildChatService(cfg *config.Config, sender chat.Sender, completer llm.Completer, safeFetch bool) *chat.Service {
	if !cfg.Chat.Enabled {
		log.Printf("Chat service disabled in config")
		return nil
	}
	if completer != nil {
		log.Printf("Chat service initialized (OpenAI-compatible provider)")
		return chat.NewServiceWithCompleter(completer, sender).WithSafeFetch(safeFetch)
	}
	apiKey := cfg.Chat.APIKey
	if apiKey == "" {
		apiKey = cfg.Reminder.OpenAIAPIKey // reuse the reminder bot's LLM key
	}
	if apiKey == "" {
		apiKey = cfg.News.OpenAIAPIKey
	}
	if apiKey == "" {
		log.Printf("Chat service disabled: no LLM api key (chat/reminder/news api key empty)")
		return nil
	}
	log.Printf("Chat service initialized (model=%s)", cfg.Chat.Model)
	return chat.NewService(apiKey, cfg.Chat.Model, sender).WithSafeFetch(safeFetch)
}

// minZaloWebhookSecret is the shortest secret_token Zalo's setWebhook accepts.
const (
	minZaloWebhookSecret = 8
	maxZaloWebhookSecret = 256
)

// buildSHA is the short git sha of this build (-ldflags "-X main.buildSHA=...").
var buildSHA = "dev"

// instanceID identifies this process; random per start, never host-derived.
var instanceID = newInstanceID()

func newInstanceID() string {
	b := make([]byte, 3)
	if _, err := rand.Read(b); err != nil {
		return "000000"
	}
	return hex.EncodeToString(b)
}

// unavailable answers 503 + Retry-After for paths that exist in no mounted route.
func unavailable(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Retry-After", "5")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = io.WriteString(w, "not available\n")
}

// withBuildHeaders stamps every response with the build and instance markers
// so a response can be attributed to the copy of the app that produced it.
func withBuildHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-EYN-Build", buildSHA)
		h.Set("X-EYN-Instance", instanceID)
		next.ServeHTTP(w, r)
	})
}

// buildAppHandler assembles the full routing table. ready is flipped by the
// caller once the handler is about to serve; /healthz reports 200 only then.
func buildAppHandler(cfg *config.Config, teleSvc *reminder.Service,
	teleService *telebot.TeleBotService, teleChat *chat.Service,
	zaloSvc *reminder.Service, zaloService *zalobot.ZaloBotService, zaloChat *chat.Service,
	ready *atomic.Bool, extra ...func(*http.ServeMux) int) (http.Handler, int) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if !ready.Load() {
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "not ready\n")
			return
		}
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("/", unavailable)
	mounted := 0
	for _, m := range extra {
		if m != nil {
			mounted += m(mux)
		}
	}

	telePath := cfg.Telegram.WebhookPath
	if telePath == "" {
		telePath = "/telegram-webhook"
	}
	teleMounted := false
	if teleService != nil && (teleSvc != nil || teleChat != nil) {
		if cfg.Telegram.WebhookSecret == "" {
			log.Printf("Telegram webhook disabled: telegram.webhook_secret is empty")
		} else {
			path := telePath
			teleMounted = true
			dispatcher := func(ctx context.Context, update telebot.Update) {
				msg := update.AnyMessage()
				if msg == nil || msg.Text == "" {
					return
				}
				if reportRun != nil && handleReportCommand(msg.Text, teleBotUsername, cfg.Telegram.ChannelID, msg.Chat.ID, reportLim,
					func() error { return reportRun(strconv.FormatInt(msg.Chat.ID, 10)) }) {
					return
				}
				if fearGreedCommand(msg.Text, teleBotUsername) {
					chatID := strconv.FormatInt(msg.Chat.ID, 10)
					replyFearGreed(ctx, sharedFearGreed(), func(t string) error {
						return teleService.SendReply(ctx, chatID, msg.MessageID, t)
					})
					return
				}
				dispatchIncoming(ctx, teleSvc, teleChat, toIncomingMessage(msg), false)
			}
			mux.Handle(path, telebot.NewWebhookHandler(cfg.Telegram.WebhookSecret, dispatcher))
			log.Printf("Telegram webhook mounted at %s", path)
			mounted++
		}
	}

	if !teleMounted {
		mux.HandleFunc(telePath, unavailable)
	}

	zaloPath := cfg.Zalo.WebhookPath
	if zaloPath == "" {
		zaloPath = "/zalo-webhook"
	}
	zaloMounted := false
	if zaloService != nil && (zaloSvc != nil || zaloChat != nil) {
		if n := len(cfg.Zalo.WebhookSecret); n < minZaloWebhookSecret || n > maxZaloWebhookSecret {
			log.Printf("Zalo webhook disabled: zalo.webhook_secret must be %d-%d characters (got %d)", minZaloWebhookSecret, maxZaloWebhookSecret, n)
		} else {
			path := zaloPath
			zaloMounted = true
			var botNames []string
			nameCtx, cancelName := context.WithTimeout(context.Background(), 10*time.Second)
			if names, err := zaloService.BotNames(nameCtx); err != nil {
				log.Printf("Zalo getMe failed (%v); group @mentions fall back to stripping one leading token", err)
			} else {
				botNames = names
			}
			cancelName()
			dispatcher := func(ctx context.Context, msg zalobot.Message) {
				dispatchZaloWith(ctx, zaloSvc, zaloChat, botNames, msg, zaloService.FetchImage)
			}
			mux.Handle(path, zalobot.NewWebhookHandler(cfg.Zalo.WebhookSecret, dispatcher))
			log.Printf("Zalo webhook mounted at %s", path)
			mounted++
		}
	}

	if !zaloMounted {
		mux.HandleFunc(zaloPath, unavailable)
	}

	return withBuildHeaders(mux), mounted
}

func startWebhookServer(cfg *config.Config, teleSvc *reminder.Service,
	teleService *telebot.TeleBotService, teleChat *chat.Service,
	zaloSvc *reminder.Service, zaloService *zalobot.ZaloBotService, zaloChat *chat.Service,
	extra ...func(*http.ServeMux) int) *http.Server {
	var ready atomic.Bool
	handler, mounted := buildAppHandler(cfg, teleSvc, teleService, teleChat, zaloSvc, zaloService, zaloChat, &ready, extra...)
	if mounted == 0 {
		return nil
	}

	addr := cfg.Server.ListenAddr
	if addr == "" {
		addr = ":8080"
	}
	server := &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
	}

	// All routes are registered; /healthz turns 200 from here on.
	ready.Store(true)
	go func() {
		log.Printf("🌐 Webhook server listening on %s (build=%s instance=%s)", addr, buildSHA, instanceID)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("Webhook server error: %v", err)
		}
	}()

	return server
}

// dispatchIncoming routes a normalized message: reminders take priority; chat
// handles wake-word messages that aren't reminder commands. addressed means the
// platform only delivers messages aimed at the bot (Zalo group @mention/reply),
// so the chat assistant answers without requiring a wake word.
// teleBotUsername is this bot's Telegram username, used to tell /cmd@us from
// /cmd@other. Nothing in config or TeleBotService knows it yet, so it is empty
// and only bare commands are answered.
var teleBotUsername = ""

// reportRun sends the price report to a chat; set by registerJobs when the
// scheduled report is enabled, nil otherwise (then /report is off).
var reportRun func(chatID string) error

var reportLim = newReportLimiter()

var (
	fearGreedOnce sync.Once
	fearGreedSrc  *pricetracker.FearGreedSource
)

var (
	p2pRateOnce sync.Once
	p2pRateRd   *pricetracker.P2PRateReader
)

// sharedP2PRate is the single USDT/VND rate reader shared by the scheduler and chat.
func sharedP2PRate() *pricetracker.P2PRateReader {
	p2pRateOnce.Do(func() { p2pRateRd = pricetracker.NewP2PRateReader() })
	return p2pRateRd
}

// sharedFearGreed is the single cached Fear & Greed reader shared by the price
// notification, the Telegram command and the Pink tool.
func sharedFearGreed() *pricetracker.FearGreedSource {
	fearGreedOnce.Do(func() { fearGreedSrc = pricetracker.NewFearGreedSource() })
	return fearGreedSrc
}

// fearGreedCommand reports whether text asks for the index directly: a bare
// /feargreed or /fng, or one suffixed with this bot's own username
// (case-insensitive). A suffix for another bot, or any suffix when the
// username is unknown (""), is not ours.
func fearGreedCommand(text, botUsername string) bool {
	f := strings.Fields(strings.ToLower(text))
	if len(f) == 0 {
		return false
	}
	c, who, hasAt := strings.Cut(f[0], "@")
	if c != "/feargreed" && c != "/fng" {
		return false
	}
	return !hasAt || (botUsername != "" && who == strings.ToLower(strings.TrimPrefix(botUsername, "@")))
}

type fearGreedGetter interface {
	Get(ctx context.Context) (pricetracker.FearGreed, error)
}

// replyFearGreed answers the direct command. A failed source yields a short
// apology line; nothing from the upstream error is sent to the chat.
func replyFearGreed(ctx context.Context, src fearGreedGetter, send func(string) error) {
	msg := "Hiện chưa lấy được chỉ số Fear & Greed, thử lại sau nhé."
	if f, err := src.Get(ctx); err != nil {
		log.Printf("fear&greed command: %v", err)
	} else {
		msg = f.Line()
	}
	if err := send(msg); err != nil {
		log.Printf("fear&greed command send error: %v", err)
	}
}

func dispatchIncoming(ctx context.Context, svc *reminder.Service, chatSvc *chat.Service, incoming reminder.IncomingMessage, addressed bool) string {
	if svc != nil && svc.Matches(incoming.Text) {
		if err := svc.HandleIncoming(ctx, incoming); err != nil {
			log.Printf("webhook dispatch error (%s): %v", incoming.Platform, err)
		}
		return "reminder"
	}
	if chatSvc != nil && addressed {
		if err := chatSvc.HandleAddressedAs(ctx, incoming.ChatID, incoming.UserID, incoming.UserName, incoming.MessageID, incoming.Text); err != nil {
			log.Printf("chat dispatch error (%s): %v", incoming.Platform, err)
		}
		return "chat"
	}
	if chatSvc != nil {
		if _, ok := chat.SplitWake(incoming.Text); ok {
			if err := chatSvc.HandleNamed(ctx, incoming.ChatID, incoming.MessageID, incoming.Text, incoming.AddressName); err != nil {
				log.Printf("chat dispatch error (%s): %v", incoming.Platform, err)
			}
			return "chat"
		}
	}
	return "ignored"
}

// dispatchZalo normalizes a Zalo message and routes it. Every Zalo message is
// treated as addressed to the bot: in 1:1 chats by definition, and in groups
// because Zalo only delivers messages that @mention the bot or reply to it (the
// leading mention is stripped before reminder matching and chat). So the chat
// assistant answers without a wake word; reminder commands keep priority.
// Telegram is unaffected (it uses dispatchIncoming with addressed=false).
func dispatchZalo(ctx context.Context, svc *reminder.Service, chatSvc *chat.Service, botNames []string, msg zalobot.Message) {
	dispatchZaloWith(ctx, svc, chatSvc, botNames, msg, nil)
}

// dispatchZaloWith also routes image messages to chat (never to the reminder
// regex service). fetchImage downloads msg.Photo; nil ignores images.
func dispatchZaloWith(ctx context.Context, svc *reminder.Service, chatSvc *chat.Service, botNames []string, msg zalobot.Message, fetchImage func(ctx context.Context, url string) ([]byte, string, error)) {
	ctx = chat.WithMeta(ctx, chat.Meta{ChatType: msg.Chat.ChatType})
	if chatSvc != nil {
		// One settings snapshot per inbound message; paused = log + record, no answer.
		var lv chat.Live
		if ctx, lv = chatSvc.CaptureLive(ctx); lv.Paused {
			chatSvc.NotePaused(ctx, msg.Chat.ID, msg.From.ID, msg.From.DisplayName)
			log.Printf("zalo dispatch: result=paused outcome=paused chat=%s", zalobot.MaskID(msg.Chat.ID))
			return
		}
	}
	if msg.Kind == "image" {
		dispatchZaloImage(ctx, chatSvc, botNames, msg, fetchImage)
		return
	}
	group := strings.EqualFold(msg.Chat.ChatType, "GROUP")
	if group {
		msg.Text = zalobot.StripLeadingMention(msg.Text, botNames)
		if msg.Text == "" {
			log.Printf("zalo dispatch: result=ignored reason=group_mention_only chat=%s", zalobot.MaskID(msg.Chat.ID))
			return
		}
	}
	result := dispatchIncoming(ctx, svc, chatSvc, toZaloIncomingMessage(msg), true)
	log.Printf("zalo dispatch: result=%s chat_type=%q chat=%s", result, zalobot.SafeField(msg.Chat.ChatType, 40), zalobot.MaskID(msg.Chat.ID))
}

func toZaloIncomingMessage(msg zalobot.Message) reminder.IncomingMessage {
	return reminder.IncomingMessage{
		Platform: reminder.PlatformZalo,
		ChatID:   msg.Chat.ID,
		UserID:   msg.From.ID,
		UserName: msg.From.DisplayName,
		Text:     msg.Text,
	}
}

func toIncomingMessage(msg *telebot.Message) reminder.IncomingMessage {
	userName := ""
	userID := ""
	addr := ""
	if msg.From != nil && msg.Chat.Type == "private" {
		addr = msg.From.AddressName()
	}
	if msg.From != nil {
		userName = msg.From.DisplayName()
		userID = strconv.FormatInt(msg.From.ID, 10)
	}
	return reminder.IncomingMessage{
		Platform:    reminder.PlatformTelegram,
		ChatID:      strconv.FormatInt(msg.Chat.ID, 10),
		UserID:      userID,
		UserName:    userName,
		AddressName: addr,
		MessageID:   msg.MessageID,
		Text:        msg.Text,
	}
}

func dispatchZaloImage(ctx context.Context, chatSvc *chat.Service, botNames []string, msg zalobot.Message, fetchImage func(ctx context.Context, url string) ([]byte, string, error)) {
	if chatSvc == nil || fetchImage == nil || msg.Photo == "" {
		log.Printf("zalo dispatch: result=ignored reason=image_unavailable chat=%s", zalobot.MaskID(msg.Chat.ID))
		return
	}
	caption := msg.Caption
	if strings.EqualFold(msg.Chat.ChatType, "GROUP") {
		caption = zalobot.StripLeadingMention(caption, botNames) // empty caption stays addressed
	}
	photo := msg.Photo
	err := chatSvc.HandleImage(ctx, msg.Chat.ID, msg.From.ID, msg.From.DisplayName, 0, caption,
		func(c context.Context) ([]byte, string, error) { return fetchImage(c, photo) })
	if err != nil {
		log.Printf("chat dispatch error (zalo image): %v", err)
		log.Printf("zalo dispatch: result=error reason=image_handle chat_type=%q chat=%s", zalobot.SafeField(msg.Chat.ChatType, 40), zalobot.MaskID(msg.Chat.ID))
		return
	}
	log.Printf("zalo dispatch: result=chat_image chat_type=%q chat=%s", zalobot.SafeField(msg.Chat.ChatType, 40), zalobot.MaskID(msg.Chat.ID))
}

// noteDBPath puts notes.db in the convo database's directory; an empty path
// uses the default data directory, and never the working directory itself.
func noteDBPath(convoPath string) string { return siblingDBPath(convoPath, "notes.db") }

// siblingDBPath is name in the convo database's directory (default data/).
func siblingDBPath(convoPath, name string) string {
	if convoPath == "" {
		convoPath = "data/convo.db"
	}
	dir := filepath.Dir(convoPath)
	if dir == "." {
		dir = "data"
	}
	return filepath.Join(dir, name)
}

// buildNoteStore opens the per-chat notes database next to the convo database
// (same data volume). It is a separate file on purpose: the convo retention
// prune never touches it, so notes live until a user deletes them. A failure
// disables notes only.
func buildNoteStore(cfg *config.Config) *note.Store {
	path := noteDBPath(cfg.Convo.DBPath)
	st, err := note.Open(path)
	if err != nil {
		log.Printf("Note store open failed: %v (notes disabled)", err)
		return nil
	}
	log.Printf("Note store initialized (db=%s)", path)
	return st
}

// noteData avoids a typed-nil interface when notes are off.
func noteData(st *note.Store) admin.NoteData {
	if st == nil {
		return nil
	}
	return st
}

// memoryData avoids a typed-nil interface when memory is off.
func memoryData(st *memory.Store) admin.MemoryData {
	if st == nil {
		return nil
	}
	return st
}

// buildConvoStore opens the Zalo conversation store; a failure disables
// recording only (the bot keeps working).
func buildConvoStore(cfg *config.Config) *convo.Store {
	c := cfg.Convo
	if !c.Enabled {
		return nil
	}
	prices, badPrices := convoPrices(c, os.Getenv("CONVO_PRICES"))
	for _, b := range badPrices {
		log.Printf("Convo price skipped: %s", b)
	}
	st, err := convo.Open(c.DBPath, convo.Options{RetentionDays: c.RetentionDays,
		PricePromptPer1K: c.PricePromptPer1K, PriceCompletionPer1K: c.PriceCompletionPer1K,
		Prices: prices, Currency: c.Currency,
		PricesFn: func() []convo.Price { // live settings win once the provider is up
			if p := botProvider.Load(); p != nil {
				return p.Snapshot(botconfig.PlatformZalo).Prices()
			}
			return prices
		},
		RetentionFn: func() int {
			if p := botProvider.Load(); p != nil {
				return p.Snapshot(botconfig.PlatformZalo).Zalo().RetentionDays
			}
			return c.RetentionDays
		}})
	if err != nil {
		log.Printf("Convo store open failed: %v (conversation recording disabled)", err)
		return nil
	}
	log.Printf("Convo store initialized (db=%s, retention_days=%d)", c.DBPath, c.RetentionDays)
	return st
}

// convoPrices merges the config-file prices with CONVO_PRICES
// ("model:prompt:completion,..." per 1M tokens); the env entry wins per model.
// Invalid entries (either source) are skipped, the rest are kept; bad describes
// each skipped entry (index and reason, never the value).
func convoPrices(c config.ConvoConfig, env string) (out []convo.Price, bad []string) {
	idx := map[string]int{}
	put := func(p convo.Price) {
		k := strings.ToLower(p.Model)
		if i, ok := idx[k]; ok {
			out[i] = p
			return
		}
		idx[k] = len(out)
		out = append(out, p)
	}
	for i, p := range c.Prices {
		cp := convo.Price{Model: strings.TrimSpace(p.Model), PromptPer1M: p.PromptPer1M, CompletionPer1M: p.CompletionPer1M}
		if err := cp.Valid(); err != nil {
			bad = append(bad, fmt.Sprintf("convo.prices[%d]: %v", i, err))
			continue
		}
		put(cp)
	}
	envP, envBad := convo.ParsePrices(env)
	for _, p := range envP {
		put(p)
	}
	for _, b := range envBad {
		bad = append(bad, "CONVO_PRICES "+b)
	}
	return out, bad
}

// adminMount returns a mux mounter for the admin UI, or nil when it is not
// fully configured (credentials + conversation store). No default password.
func adminMount(cfg *config.Config, store *convo.Store, notes *note.Store, memStore *memory.Store) func(*http.ServeMux) int {
	a := cfg.Admin
	if a.Username == "" || (a.PasswordHash == "" && a.PasswordHashB64 == "") {
		log.Printf("Admin UI disabled: admin.username and admin.password_hash (or password_hash_b64) are not both set")
		return nil
	}
	if store == nil {
		log.Printf("Admin UI disabled: conversation store is not available")
		return nil
	}
	h, err := admin.New(admin.Config{Username: a.Username, PasswordHash: a.PasswordHash, PasswordHashB64: a.PasswordHashB64, SessionSecret: a.SessionSecret, ResetPassword: a.PasswordReset}, store, admin.Options{Bots: botProvider.Load(), Notes: noteData(notes), Memory: memoryData(memStore)})
	if err != nil {
		log.Printf("Admin UI disabled: %v", err)
		return nil
	}
	return func(mux *http.ServeMux) int {
		h.Mount(mux)
		log.Printf("Admin UI mounted at /admin")
		return 1
	}
}

// zaloModel names the model the Zalo assistant actually calls: the
// OpenAI-compatible one when that completer is in use, else the Anthropic chat model.
func zaloModel(cfg *config.Config, completer llm.Completer) string {
	if completer != nil {
		return cfg.LLMOpenAI.Model
	}
	return cfg.Chat.Model
}
