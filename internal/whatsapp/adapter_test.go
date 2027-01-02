package whatsapp

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"go.mau.fi/whatsmeow/util/gcmutil"
	"go.mau.fi/whatsmeow/util/hkdfutil"
	"google.golang.org/protobuf/proto"

	"watui/internal/config"
	"watui/internal/domain"
)

func TestBuildImageThumbnail(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 1600, 1000))
	for y := 0; y < source.Bounds().Dy(); y++ {
		for x := 0; x < source.Bounds().Dx(); x++ {
			source.SetRGBA(x, y, color.RGBA{
				R: uint8(x * 255 / source.Bounds().Dx()),
				G: uint8(y * 255 / source.Bounds().Dy()),
				B: 96,
				A: 255,
			})
		}
	}

	var sourceData bytes.Buffer
	if err := png.Encode(&sourceData, source); err != nil {
		t.Fatalf("encode source image: %v", err)
	}

	thumbnail, width, height, err := buildImageThumbnail(sourceData.Bytes())
	if err != nil {
		t.Fatalf("build image thumbnail: %v", err)
	}
	if width != 1600 || height != 1000 {
		t.Fatalf("expected original dimensions 1600x1000, got %dx%d", width, height)
	}
	if len(thumbnail) == 0 || len(thumbnail) > maxImageThumbnailBytes {
		t.Fatalf("expected non-empty thumbnail <= %d bytes, got %d", maxImageThumbnailBytes, len(thumbnail))
	}

	decoded, format, err := image.Decode(bytes.NewReader(thumbnail))
	if err != nil {
		t.Fatalf("decode generated thumbnail: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("expected JPEG thumbnail, got %q", format)
	}
	if max(decoded.Bounds().Dx(), decoded.Bounds().Dy()) > maxImageThumbnailDimension {
		t.Fatalf("thumbnail dimensions too large: %v", decoded.Bounds())
	}
}

func TestBuildImageThumbnail_TransparentPNG(t *testing.T) {
	// 50x50 transparent image with nothing drawn (all transparent alpha=0)
	source := image.NewRGBA(image.Rect(0, 0, 50, 50))
	var sourceData bytes.Buffer
	if err := png.Encode(&sourceData, source); err != nil {
		t.Fatalf("encode transparent image: %v", err)
	}

	thumbnail, width, height, err := buildImageThumbnail(sourceData.Bytes())
	if err != nil {
		t.Fatalf("build thumbnail: %v", err)
	}
	if width != 50 || height != 50 {
		t.Fatalf("expected dimensions 50x50, got %dx%d", width, height)
	}

	decoded, format, err := image.Decode(bytes.NewReader(thumbnail))
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("expected format jpeg, got %s", format)
	}

	// Verify transparent pixel defaults to black in JPEG
	r, g, b, _ := decoded.At(10, 10).RGBA()
	// RGBA() returns 16-bit colors [0, 0xffff]. Black is close to 0.
	if r > 0x2000 || g > 0x2000 || b > 0x2000 {
		t.Errorf("expected black background for transparent image in JPEG thumbnail, got R:%d G:%d B:%d", r, g, b)
	}
}

func TestExtractDomainMessage(t *testing.T) {
	// Adapter instance with dummy fields for testing extraction
	adapter := &Adapter{}

	testChatJID := types.NewJID("1234567890", "s.whatsapp.net")
	testSenderJID := types.NewJID("1234567890", "s.whatsapp.net")
	testTimestamp := time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		evt          *events.Message
		expectedType domain.MessageType
		expectedBody string
	}{
		{
			name: "plain conversation text",
			evt: &events.Message{
				Info: types.MessageInfo{
					MessageSource: types.MessageSource{
						Chat:     testChatJID,
						Sender:   testSenderJID,
						IsFromMe: false,
					},
					ID:        "MSG123",
					Timestamp: testTimestamp,
				},
				Message: &waE2E.Message{
					Conversation: proto.String("Hello from Linux!"),
				},
			},
			expectedType: domain.MessageTypeText,
			expectedBody: "Hello from Linux!",
		},
		{
			name: "extended text message",
			evt: &events.Message{
				Info: types.MessageInfo{
					MessageSource: types.MessageSource{
						Chat:     testChatJID,
						Sender:   testSenderJID,
						IsFromMe: true,
					},
					ID:        "MSG124",
					Timestamp: testTimestamp,
				},
				Message: &waE2E.Message{
					ExtendedTextMessage: &waE2E.ExtendedTextMessage{
						Text: proto.String("Check this link: https://example.com"),
					},
				},
			},
			expectedType: domain.MessageTypeText,
			expectedBody: "Check this link: https://example.com",
		},
		{
			name: "image message with caption",
			evt: &events.Message{
				Info: types.MessageInfo{
					MessageSource: types.MessageSource{
						Chat:   testChatJID,
						Sender: testSenderJID,
					},
					ID:        "MSG125",
					Timestamp: testTimestamp,
				},
				Message: &waE2E.Message{
					ImageMessage: &waE2E.ImageMessage{
						Caption: proto.String("Look at this screenshot"),
					},
				},
			},
			expectedType: domain.MessageTypeImage,
			expectedBody: "Look at this screenshot",
		},
		{
			name: "reaction message",
			evt: &events.Message{
				Info: types.MessageInfo{
					MessageSource: types.MessageSource{
						Chat:   testChatJID,
						Sender: testSenderJID,
					},
					ID:        "MSG126",
					Timestamp: testTimestamp,
				},
				Message: &waE2E.Message{
					ReactionMessage: &waE2E.ReactionMessage{
						Text: proto.String("+1"),
					},
				},
			},
			expectedType: domain.MessageTypeReaction,
			expectedBody: "[Reaction: +1]",
		},
		{
			name: "video message with gif playback",
			evt: &events.Message{
				Info: types.MessageInfo{
					MessageSource: types.MessageSource{
						Chat:   testChatJID,
						Sender: testSenderJID,
					},
					ID:        "GIF123",
					Timestamp: testTimestamp,
				},
				Message: &waE2E.Message{
					VideoMessage: &waE2E.VideoMessage{
						GifPlayback: proto.Bool(true),
					},
				},
			},
			expectedType: domain.MessageTypeVideo,
			expectedBody: "[GIF]",
		},
		{
			name: "video message with gif playback and caption",
			evt: &events.Message{
				Info: types.MessageInfo{
					MessageSource: types.MessageSource{
						Chat:   testChatJID,
						Sender: testSenderJID,
					},
					ID:        "GIF124",
					Timestamp: testTimestamp,
				},
				Message: &waE2E.Message{
					VideoMessage: &waE2E.VideoMessage{
						GifPlayback: proto.Bool(true),
						Caption:     proto.String("Dancing cat"),
					},
				},
			},
			expectedType: domain.MessageTypeVideo,
			expectedBody: "Dancing cat",
		},
	}

	for _, tc := range tests {
		msg, ok := adapter.extractDomainMessage(tc.evt)
		if !ok {
			t.Fatalf("[%s] Expected ok=true, got false", tc.name)
		}
		if msg.Type != tc.expectedType {
			t.Errorf("[%s] Expected type %q, got %q", tc.name, tc.expectedType, msg.Type)
		}
		if msg.Body != tc.expectedBody {
			t.Errorf("[%s] Expected body %q, got %q", tc.name, tc.expectedBody, msg.Body)
		}
		if msg.ID != tc.evt.Info.ID {
			t.Errorf("[%s] Expected ID %q, got %q", tc.name, tc.evt.Info.ID, msg.ID)
		}
	}

	// Test protocol / sender key distribution message is dropped
	protocolEvt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:   testChatJID,
				Sender: testSenderJID,
			},
			ID: "PROTO1",
		},
		Message: &waE2E.Message{
			SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{},
		},
	}
	_, ok := adapter.extractDomainMessage(protocolEvt)
	if ok {
		t.Errorf("Expected SenderKeyDistributionMessage to be filtered out (ok=false), but got ok=true")
	}
}

func TestChatHistoryStorageAndCyclicPruning(t *testing.T) {
	// Create an in-memory SQLite database
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open in-memory db: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS watui_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		chat_name TEXT,
		sender TEXT NOT NULL,
		sender_name TEXT,
		timestamp INTEGER NOT NULL,
		body TEXT,
		type TEXT,
		is_from_me BOOLEAN,
		quoted_id TEXT,
		quoted_text TEXT,
		quoted_sender TEXT,
		quoted_chat_id TEXT,
		quoted_chat_name TEXT,
		is_edit BOOLEAN,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN,
		raw_message BLOB,
		status TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_watui_messages_chat_ts ON watui_messages(chat_id, timestamp DESC);
	CREATE TABLE IF NOT EXISTS watui_media_cache (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		raw_message BLOB NOT NULL,
		timestamp INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_watui_media_cache_ts ON watui_media_cache(timestamp DESC);`)
	if err != nil {
		t.Fatalf("Failed to create tables: %v", err)
	}

	persistTrue := true
	cfg := &config.Config{
		PersistChatHistory:   &persistTrue,
		CycleMsgCountPerChat: 5, // Small cap of 5 messages for test
	}

	adapter := &Adapter{
		localDB:   db,
		appConfig: cfg,
	}

	chatID := "testuser@s.whatsapp.net"
	baseTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	// Insert 8 messages for chatID
	for i := 1; i <= 8; i++ {
		adapter.saveHistoryMessage(domain.Message{
			ID:        fmt.Sprintf("MSG%d", i),
			ChatID:    chatID,
			Sender:    chatID,
			Timestamp: baseTime.Add(time.Duration(i) * time.Minute),
			Body:      fmt.Sprintf("Body %d", i),
			Type:      domain.MessageTypeText,
		})
	}

	// 1. Verify cyclic pruning: only 5 newest messages should remain (MSG4 to MSG8)
	var count int
	_ = db.QueryRow("SELECT COUNT(*) FROM watui_messages WHERE chat_id = ?", chatID).Scan(&count)
	if count != 5 {
		t.Fatalf("Expected 5 messages after cyclic pruning, got %d", count)
	}

	// 2. Fetch latest 3 messages
	msgs, err := adapter.GetChatHistory(context.Background(), chatID, 3, time.Time{})
	if err != nil {
		t.Fatalf("Failed to get chat history: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("Expected 3 messages, got %d", len(msgs))
	}
	// Should be MSG6, MSG7, MSG8 in chronological order
	if msgs[0].ID != "MSG6" || msgs[1].ID != "MSG7" || msgs[2].ID != "MSG8" {
		t.Errorf("Expected [MSG6, MSG7, MSG8], got [%s, %s, %s]", msgs[0].ID, msgs[1].ID, msgs[2].ID)
	}

	// 3. Paginate older messages before MSG6
	olderMsgs, err := adapter.GetChatHistory(context.Background(), chatID, 3, msgs[0].Timestamp)
	if err != nil {
		t.Fatalf("Failed to paginate older chat history: %v", err)
	}
	if len(olderMsgs) != 2 {
		t.Fatalf("Expected 2 older messages (MSG4, MSG5), got %d", len(olderMsgs))
	}
	if olderMsgs[0].ID != "MSG4" || olderMsgs[1].ID != "MSG5" {
		t.Errorf("Expected [MSG4, MSG5], got [%s, %s]", olderMsgs[0].ID, olderMsgs[1].ID)
	}
}

func TestMediaCachePersistence(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open in-memory db: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS watui_media_cache (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		raw_message BLOB NOT NULL,
		timestamp INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_watui_media_cache_ts ON watui_media_cache(timestamp DESC);
	CREATE TABLE IF NOT EXISTS watui_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		chat_name TEXT,
		sender TEXT NOT NULL,
		sender_name TEXT,
		timestamp INTEGER NOT NULL,
		body TEXT,
		type TEXT,
		is_from_me BOOLEAN,
		quoted_id TEXT,
		quoted_text TEXT,
		quoted_sender TEXT,
		quoted_chat_id TEXT,
		quoted_chat_name TEXT,
		is_edit BOOLEAN,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN,
		raw_message BLOB,
		status TEXT
	);
	CREATE TABLE IF NOT EXISTS watui_unread_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN,
		raw_message BLOB
	);`)
	if err != nil {
		t.Fatalf("Failed to create tables: %v", err)
	}

	persistTrue := true
	cfg := &config.Config{
		PersistChatHistory:   &persistTrue,
		CycleMsgCountPerChat: 30,
	}

	adapter := &Adapter{
		localDB:    db,
		appConfig:  cfg,
		mediaCache: make(map[string]*waE2E.Message),
	}

	chatID := "123456789-987654@g.us"
	msgID := "MEDIA123"
	caption := "Test Image"
	rawMsg := &waE2E.Message{
		ImageMessage: &waE2E.ImageMessage{
			Caption: &caption,
		},
	}

	// 1. Cache media message
	adapter.cacheMediaMessage(msgID, chatID, rawMsg, time.Now())

	// 2. Also save into history
	adapter.saveHistoryMessage(domain.Message{
		ID:        msgID,
		ChatID:    chatID,
		Sender:    chatID,
		Timestamp: time.Now(),
		Body:      "[Image]",
		Type:      domain.MessageTypeImage,
	}, rawMsg)

	// Verify it was saved to watui_media_cache table
	var dbCount int
	err = db.QueryRow("SELECT COUNT(*) FROM watui_media_cache WHERE id = ?", msgID).Scan(&dbCount)
	if err != nil || dbCount != 1 {
		t.Fatalf("Expected 1 row in watui_media_cache, got %d (err: %v)", dbCount, err)
	}

	// Verify raw_message in watui_messages
	var rawBlob []byte
	err = db.QueryRow("SELECT raw_message FROM watui_messages WHERE id = ?", msgID).Scan(&rawBlob)
	if err != nil || len(rawBlob) == 0 {
		t.Fatalf("Expected non-empty raw_message in watui_messages, got len=%d (err: %v)", len(rawBlob), err)
	}

	// 3. Dismiss unread on chat should NOT delete watui_media_cache
	_ = adapter.DismissUnread(context.Background(), chatID)
	err = db.QueryRow("SELECT COUNT(*) FROM watui_media_cache WHERE id = ?", msgID).Scan(&dbCount)
	if err != nil || dbCount != 1 {
		t.Fatalf("Expected watui_media_cache to survive DismissUnread, got %d", dbCount)
	}

	// 4. Clear in-memory cache to simulate daemon restart
	adapter.mediaMu.Lock()
	adapter.mediaCache = make(map[string]*waE2E.Message)
	adapter.mediaMu.Unlock()

	if adapter.getCachedMediaMessage(msgID) != nil {
		t.Fatal("Expected memory cache to be cleared")
	}

	// 5. Test DownloadMedia fallback queries SQLite watui_media_cache
	// (Will fail at a.client.Download because client is nil, but should NOT fail with "media metadata not found")
	_, dlErr := adapter.DownloadMedia(context.Background(), domain.Message{
		ID:     msgID,
		ChatID: chatID,
		Type:   domain.MessageTypeImage,
	})
	if dlErr == nil || strings.Contains(dlErr.Error(), "media metadata not found") {
		t.Fatalf("Expected DownloadMedia to find metadata and fail on client nil, got: %v", dlErr)
	}
}

func TestUnreadReplyRetention(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open in-memory db: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS watui_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		chat_name TEXT,
		sender TEXT NOT NULL,
		sender_name TEXT,
		timestamp INTEGER NOT NULL,
		body TEXT,
		type TEXT,
		is_from_me BOOLEAN,
		quoted_id TEXT,
		quoted_text TEXT,
		quoted_sender TEXT,
		quoted_chat_id TEXT,
		quoted_chat_name TEXT,
		is_edit BOOLEAN,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN,
		raw_message BLOB,
		status TEXT
	);
	CREATE TABLE IF NOT EXISTS watui_unread_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		chat_name TEXT,
		sender TEXT NOT NULL,
		sender_name TEXT,
		timestamp INTEGER NOT NULL,
		body TEXT,
		type TEXT,
		is_from_me BOOLEAN,
		quoted_id TEXT,
		quoted_text TEXT,
		quoted_sender TEXT,
		quoted_chat_id TEXT,
		quoted_chat_name TEXT,
		is_edit BOOLEAN,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN,
		raw_message BLOB
	);`)
	if err != nil {
		t.Fatalf("Failed to create tables: %v", err)
	}

	persistTrue := true
	cfg := &config.Config{
		PersistChatHistory:   &persistTrue,
		CycleMsgCountPerChat: 30,
	}

	adapter := &Adapter{
		localDB:   db,
		appConfig: cfg,
	}

	chatID := "group123@g.us"

	// 1. Save an earlier message to watui_messages (representing a message in cyclic cache)
	adapter.saveHistoryMessage(domain.Message{
		ID:         "MSG_EARLIER",
		ChatID:     chatID,
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Timestamp:  time.Now().Add(-10 * time.Minute),
		Body:       "Original question?",
		Type:       domain.MessageTypeText,
	})

	// 2. Save an unread message that replies to MSG_EARLIER with explicit QuotedText & QuotedSender
	replyMsg1 := domain.Message{
		ID:           "REPLY_1",
		ChatID:       chatID,
		Sender:       "bob@s.whatsapp.net",
		SenderName:   "Bob",
		Timestamp:    time.Now().Add(-5 * time.Minute),
		Body:         "Yes, here is the answer",
		Type:         domain.MessageTypeText,
		QuotedID:     "MSG_EARLIER",
		QuotedText:   "Original question?",
		QuotedSender: "Alice",
	}
	adapter.saveUnreadMessage(replyMsg1)

	// 3. Save another unread message that replies to MSG_EARLIER but QuotedText was empty in the wire event
	replyMsg2 := domain.Message{
		ID:         "REPLY_2",
		ChatID:     chatID,
		Sender:     "charlie@s.whatsapp.net",
		SenderName: "Charlie",
		Timestamp:  time.Now().Add(-2 * time.Minute),
		Body:       "Me too",
		Type:       domain.MessageTypeText,
		QuotedID:   "MSG_EARLIER", // QuotedText is empty
	}
	adapter.saveUnreadMessage(replyMsg2)

	// 4. Retrieve unread messages as if opening a new TUI session
	unreads, err := adapter.GetUnreadMessages(context.Background())
	if err != nil {
		t.Fatalf("GetUnreadMessages failed: %v", err)
	}
	if len(unreads) != 2 {
		t.Fatalf("Expected 2 unread messages, got %d", len(unreads))
	}

	// Verify reply 1 retained QuotedID, QuotedText, QuotedSender
	if unreads[0].QuotedID != "MSG_EARLIER" {
		t.Errorf("Expected QuotedID MSG_EARLIER, got %q", unreads[0].QuotedID)
	}
	if unreads[0].QuotedText != "Original question?" {
		t.Errorf("Expected QuotedText 'Original question?', got %q", unreads[0].QuotedText)
	}
	if unreads[0].QuotedSender != "Alice" {
		t.Errorf("Expected QuotedSender 'Alice', got %q", unreads[0].QuotedSender)
	}

	// Verify reply 2 had its QuotedText and QuotedSender automatically resolved from watui_messages!
	if unreads[1].QuotedID != "MSG_EARLIER" {
		t.Errorf("Expected QuotedID MSG_EARLIER, got %q", unreads[1].QuotedID)
	}
	if unreads[1].QuotedText != "Original question?" {
		t.Errorf("Expected QuotedText resolved to 'Original question?', got %q", unreads[1].QuotedText)
	}
	if unreads[1].QuotedSender != "Alice" {
		t.Errorf("Expected QuotedSender resolved to 'Alice', got %q", unreads[1].QuotedSender)
	}
}

func TestResolveMentionsInText(t *testing.T) {
	adapter := &Adapter{}

	// Test 1: no mentions
	text := "Hello world"
	if res := adapter.resolveMentionsInText(text); res != text {
		t.Errorf("Expected %q, got %q", text, res)
	}

	// Test 2: email addresses should not be mangled
	emailText := "hello user@example.com or user@12345.com"
	if res := adapter.resolveMentionsInText(emailText); res != emailText {
		t.Errorf("Expected %q, got %q", emailText, res)
	}
}

func TestGetGroupParticipants(t *testing.T) {
	adapter := &Adapter{
		groupParticipants: map[string][]domain.Contact{
			"group1@g.us": {
				{JID: "919876543210@s.whatsapp.net", Name: "Alice"},
				{JID: "919876543211@s.whatsapp.net", Name: "Bob"},
			},
		},
	}

	participants, err := adapter.GetGroupParticipants(context.Background(), "group1@g.us")
	if err != nil {
		t.Fatalf("GetGroupParticipants failed: %v", err)
	}
	if len(participants) != 2 {
		t.Fatalf("Expected 2 participants, got %d", len(participants))
	}
	if participants[0].Name != "Alice" || participants[1].Name != "Bob" {
		t.Errorf("Unexpected participants: %v", participants)
	}
}

func TestReactionQuotedAssociation(t *testing.T) {
	adapter := &Adapter{}
	chatJID := types.NewJID("120363430194759319", "g.us")
	senderJID := types.NewJID("919876543210", "s.whatsapp.net")
	targetSender := "919876543211@s.whatsapp.net"

	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:   chatJID,
				Sender: senderJID,
			},
			ID:        "REACT_MSG_1",
			Timestamp: time.Now(),
		},
		Message: &waE2E.Message{
			ReactionMessage: &waE2E.ReactionMessage{
				Key: &waCommon.MessageKey{
					RemoteJID:   proto.String(chatJID.String()),
					ID:          proto.String("ORIG_MSG_42"),
					Participant: proto.String(targetSender),
				},
				Text: proto.String("❤️"),
			},
		},
	}

	msg, ok := adapter.extractDomainMessage(evt)
	if !ok {
		t.Fatalf("Expected extractDomainMessage ok=true, got false")
	}
	if msg.Type != domain.MessageTypeReaction {
		t.Errorf("Expected MessageTypeReaction, got %s", msg.Type)
	}
	if msg.Body != "[Reaction: ❤️]" {
		t.Errorf("Expected [Reaction: ❤️], got %s", msg.Body)
	}
	if msg.QuotedID != "ORIG_MSG_42" {
		t.Errorf("Expected QuotedID ORIG_MSG_42, got %q", msg.QuotedID)
	}
	if msg.QuotedSender != "919876543211" {
		t.Errorf("Expected QuotedSender 919876543211, got %q", msg.QuotedSender)
	}
}

func TestReactMessageHistoryPersistence(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open sqlite: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS watui_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		chat_name TEXT,
		sender TEXT NOT NULL,
		sender_name TEXT,
		timestamp INTEGER NOT NULL,
		body TEXT NOT NULL,
		type TEXT NOT NULL,
		is_from_me BOOLEAN NOT NULL,
		quoted_id TEXT,
		quoted_text TEXT,
		quoted_sender TEXT,
		quoted_chat_id TEXT,
		quoted_chat_name TEXT,
		is_edit BOOLEAN,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN,
		raw_message BLOB,
		status TEXT
	);`)
	if err != nil {
		t.Fatalf("Failed to create table: %v", err)
	}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS watui_unread_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		quoted_id TEXT,
		is_from_me BOOLEAN NOT NULL,
		type TEXT NOT NULL,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN
	);`)
	if err != nil {
		t.Fatalf("Failed to create table: %v", err)
	}

	adapter := &Adapter{
		localDB:   db,
		appConfig: &config.Config{},
	}

	chatID := "123456789@s.whatsapp.net"
	msgID := "MSG_TO_REACT"

	// 1. Initial message exists in chat
	_, _ = db.Exec(`INSERT INTO watui_messages (id, chat_id, chat_name, sender, sender_name, timestamp, body, type, is_from_me, status)
		VALUES (?, ?, 'Alice', '123456789@s.whatsapp.net', 'Alice', ?, 'Hello world!', 'text', 0, 'delivered')`,
		msgID, chatID, time.Now().Add(-5*time.Minute).Unix(),
	)

	// 2. React with 🔥
	adapter.updateLocalReaction(context.Background(), chatID, msgID, "🔥")

	// Verify history contains reaction
	history, err := adapter.GetChatHistory(context.Background(), chatID, 10, time.Time{})
	if err != nil {
		t.Fatalf("GetChatHistory failed: %v", err)
	}

	foundReaction := false
	for _, m := range history {
		if m.Type == domain.MessageTypeReaction && m.QuotedID == msgID && m.Body == "[Reaction: 🔥]" && m.IsFromMe {
			foundReaction = true
			if m.QuotedText != "Hello world!" {
				t.Errorf("Expected QuotedText 'Hello world!', got %q", m.QuotedText)
			}
			break
		}
	}
	if !foundReaction {
		t.Fatalf("Expected reaction 🔥 in history, got %+v", history)
	}

	// 3. Remove reaction
	adapter.updateLocalReaction(context.Background(), chatID, msgID, "")

	// Verify history no longer contains reaction
	historyAfterRemove, err := adapter.GetChatHistory(context.Background(), chatID, 10, time.Time{})
	if err != nil {
		t.Fatalf("GetChatHistory failed: %v", err)
	}
	for _, m := range historyAfterRemove {
		if m.Type == domain.MessageTypeReaction && m.QuotedID == msgID && m.IsFromMe {
			t.Errorf("Expected reaction to be deleted from history, found %+v", m)
		}
	}
}

func TestConvertGifToMp4(t *testing.T) {
	// Create sample animated GIF in memory (odd dimensions to test padding scale)
	rect := image.Rect(0, 0, 61, 61)
	pal := color.Palette{color.Black, color.White}
	img1 := image.NewPaletted(rect, pal)
	img2 := image.NewPaletted(rect, pal)
	img2.Set(10, 10, color.White)
	g := &gif.GIF{
		Image: []*image.Paletted{img1, img2},
		Delay: []int{10, 10},
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("Failed to encode test GIF: %v", err)
	}

	_, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed, skipping GIF conversion test")
	}

	mp4Data, err := convertGifToMp4(context.Background(), buf.Bytes())
	if err != nil {
		t.Fatalf("convertGifToMp4 failed: %v", err)
	}
	if len(mp4Data) == 0 {
		t.Fatalf("convertGifToMp4 returned empty data")
	}
	// Verify MP4 signature (ftyp)
	if !bytes.Contains(mp4Data[:min(len(mp4Data), 32)], []byte("ftyp")) {
		t.Errorf("Converted data does not have MP4 ftyp box signature")
	}
}

func TestExtractEditProtocolInfo(t *testing.T) {
	newText := "Edited text content"
	innerContent := &waE2E.Message{
		Conversation: proto.String(newText),
	}

	// 1. Direct ProtocolMessage in evt.Message
	evt1 := &events.Message{
		Message: &waE2E.Message{
			ProtocolMessage: &waE2E.ProtocolMessage{
				Key: &waCommon.MessageKey{
					ID:        proto.String("ORIG_1"),
					RemoteJID: proto.String("12345@s.whatsapp.net"),
				},
				Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
				EditedMessage: innerContent,
			},
		},
	}
	tid, tchat, newMsg, isEdit := extractEditProtocolInfo(evt1)
	if !isEdit || tid != "ORIG_1" || tchat != "12345@s.whatsapp.net" || newMsg == nil {
		t.Fatalf("Direct edit extraction failed: got isEdit=%v, tid=%s, tchat=%s", isEdit, tid, tchat)
	}

	// 2. Wrapped in EditedMessage inside evt.Message
	evt2 := &events.Message{
		Message: &waE2E.Message{
			EditedMessage: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{
					ProtocolMessage: &waE2E.ProtocolMessage{
						Key: &waCommon.MessageKey{
							ID:        proto.String("ORIG_2"),
							RemoteJID: proto.String("group1@g.us"),
						},
						Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
						EditedMessage: innerContent,
					},
				},
			},
		},
	}
	tid, tchat, newMsg, isEdit = extractEditProtocolInfo(evt2)
	if !isEdit || tid != "ORIG_2" || tchat != "group1@g.us" || newMsg == nil {
		t.Fatalf("EditedMessage extraction failed: got isEdit=%v, tid=%s, tchat=%s", isEdit, tid, tchat)
	}

	// 3. Wrapped in DeviceSentMessage -> EditedMessage in RawMessage
	evt3 := &events.Message{
		RawMessage: &waE2E.Message{
			DeviceSentMessage: &waE2E.DeviceSentMessage{
				DestinationJID: proto.String("dest@s.whatsapp.net"),
				Message: &waE2E.Message{
					EditedMessage: &waE2E.FutureProofMessage{
						Message: &waE2E.Message{
							ProtocolMessage: &waE2E.ProtocolMessage{
								Key: &waCommon.MessageKey{
									ID:        proto.String("ORIG_3"),
									RemoteJID: proto.String("dest@s.whatsapp.net"),
								},
								Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
								EditedMessage: innerContent,
							},
						},
					},
				},
			},
		},
	}
	tid, tchat, newMsg, isEdit = extractEditProtocolInfo(evt3)
	if !isEdit || tid != "ORIG_3" || tchat != "dest@s.whatsapp.net" || newMsg == nil {
		t.Fatalf("DeviceSentMessage edit extraction failed: got isEdit=%v, tid=%s, tchat=%s", isEdit, tid, tchat)
	}

	// 4. Fallback when whatsmeow already set IsEdit = true and unpacked Message
	evt4 := &events.Message{
		Info: types.MessageInfo{
			ID: "ORIG_4",
			MessageSource: types.MessageSource{
				Chat: types.NewJID("user4", "s.whatsapp.net"),
			},
		},
		IsEdit:  true,
		Message: innerContent,
	}
	tid, tchat, newMsg, isEdit = extractEditProtocolInfo(evt4)
	if !isEdit || tid != "ORIG_4" || newMsg != innerContent {
		t.Fatalf("IsEdit fallback failed: got isEdit=%v, tid=%s, tchat=%s", isEdit, tid, tchat)
	}
}

func TestExtractRevokeProtocolInfo(t *testing.T) {
	// 1. Direct Revoke
	evt1 := &events.Message{
		Message: &waE2E.Message{
			ProtocolMessage: &waE2E.ProtocolMessage{
				Key: &waCommon.MessageKey{
					ID: proto.String("REVOKE_1"),
				},
				Type: waE2E.ProtocolMessage_REVOKE.Enum(),
			},
		},
	}
	id, isRevoke := extractRevokeProtocolInfo(evt1)
	if !isRevoke || id != "REVOKE_1" {
		t.Fatalf("Direct revoke failed: got isRevoke=%v, id=%s", isRevoke, id)
	}

	// 2. Wrapped in EphemeralMessage
	evt2 := &events.Message{
		Message: &waE2E.Message{
			EphemeralMessage: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{
					ProtocolMessage: &waE2E.ProtocolMessage{
						Key: &waCommon.MessageKey{
							ID: proto.String("REVOKE_2"),
						},
						Type: waE2E.ProtocolMessage_REVOKE.Enum(),
					},
				},
			},
		},
	}
	id, isRevoke = extractRevokeProtocolInfo(evt2)
	if !isRevoke || id != "REVOKE_2" {
		t.Fatalf("Ephemeral revoke failed: got isRevoke=%v, id=%s", isRevoke, id)
	}
}

func TestRevokeMessagePersistenceAndNotification(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open memory db: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS watui_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		chat_name TEXT,
		sender TEXT NOT NULL,
		sender_name TEXT,
		timestamp INTEGER NOT NULL,
		body TEXT NOT NULL,
		type TEXT NOT NULL,
		is_from_me BOOLEAN NOT NULL,
		quoted_id TEXT,
		quoted_text TEXT,
		quoted_sender TEXT,
		quoted_chat_id TEXT,
		quoted_chat_name TEXT,
		is_edit BOOLEAN,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN,
		raw_message BLOB,
		status TEXT
	);
	CREATE TABLE IF NOT EXISTS watui_unread_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		chat_name TEXT,
		sender TEXT NOT NULL,
		sender_name TEXT,
		timestamp INTEGER NOT NULL,
		body TEXT NOT NULL,
		type TEXT NOT NULL,
		is_from_me BOOLEAN NOT NULL,
		quoted_id TEXT,
		quoted_text TEXT,
		quoted_sender TEXT,
		quoted_chat_id TEXT,
		quoted_chat_name TEXT,
		is_edit BOOLEAN,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN,
		raw_message BLOB
	);`)
	if err != nil {
		t.Fatalf("Failed to create tables: %v", err)
	}

	persistTrue := true
	cfg := &config.Config{
		PersistChatHistory:   &persistTrue,
		CycleMsgCountPerChat: 30,
	}

	adapter := &Adapter{
		localDB:   db,
		appConfig: cfg,
	}

	// Insert an initial message
	initialMsg := domain.Message{
		ID:         "MSG_DELETED",
		ChatID:     "chat1@s.whatsapp.net",
		ChatName:   "Friend",
		Sender:     "friend@s.whatsapp.net",
		SenderName: "Friend",
		Body:       "Confidential Secret Message",
		Timestamp:  time.Now(),
		Type:       domain.MessageTypeText,
	}
	adapter.saveHistoryMessage(initialMsg)
	adapter.saveUnreadMessage(initialMsg)

	var notified domain.Message
	adapter.OnMessage(func(m domain.Message) {
		notified = m
	})

	// Dispatch REVOKE event
	evt := &events.Message{
		Info: types.MessageInfo{
			ID: "REVOKE_EVENT_ID",
			MessageSource: types.MessageSource{
				Chat:     types.NewJID("chat1", types.DefaultUserServer),
				Sender:   types.NewJID("friend", types.DefaultUserServer),
				IsFromMe: false,
			},
			Timestamp: time.Now(),
		},
		Message: &waE2E.Message{
			ProtocolMessage: &waE2E.ProtocolMessage{
				Key: &waCommon.MessageKey{
					ID: proto.String("MSG_DELETED"),
				},
				Type: waE2E.ProtocolMessage_REVOKE.Enum(),
			},
		},
	}
	adapter.handleEvent(evt)

	// Verify notification received
	if !notified.IsRevoke {
		t.Fatalf("Expected notified message to have IsRevoke=true, got %v", notified.IsRevoke)
	}
	if notified.ID != "MSG_DELETED" {
		t.Errorf("Expected notified ID=MSG_DELETED, got %s", notified.ID)
	}
	if notified.Body != "Confidential Secret Message" {
		t.Errorf("Expected notified Body to retain deleted text, got %s", notified.Body)
	}

	// Verify message in DB was marked is_revoke=1 and NOT deleted
	var isRevoke bool
	var body string
	err = db.QueryRow("SELECT is_revoke, body FROM watui_messages WHERE id = ?", "MSG_DELETED").Scan(&isRevoke, &body)
	if err != nil {
		t.Fatalf("Expected message to remain in watui_messages: %v", err)
	}
	if !isRevoke {
		t.Errorf("Expected is_revoke=true in watui_messages")
	}
	if body != "Confidential Secret Message" {
		t.Errorf("Expected body to be preserved in watui_messages, got %s", body)
	}
}

func TestIncomingEditAndRevokeSurviveDatabaseReopen(t *testing.T) {
	ctx := context.Background()
	cfg := Config{
		DBPath: filepath.Join(t.TempDir(), "watui.db"),
		AppConfig: &config.Config{
			PersistChatHistory:   proto.Bool(true),
			CycleMsgCountPerChat: 30,
		},
	}
	adapter, err := NewAdapter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Disconnect()

	chat := types.NewJID("15550001111", types.DefaultUserServer)
	now := time.Now()
	dispatch := func(id string, timestamp time.Time, raw *waE2E.Message) {
		evt := &events.Message{
			Info: types.MessageInfo{
				ID: id,
				MessageSource: types.MessageSource{
					Chat:   chat,
					Sender: chat,
				},
				PushName:  "Test contact",
				Timestamp: timestamp,
			},
			RawMessage: raw,
		}
		adapter.handleEvent(evt.UnwrapRaw())
	}
	dispatch("deleted", now.Add(-3*time.Minute), &waE2E.Message{Conversation: proto.String("Text before deletion")})
	dispatch("edited", now.Add(-2*time.Minute), &waE2E.Message{Conversation: proto.String("Text before edit")})
	dispatch("revoke-event", now.Add(-time.Minute), &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_REVOKE.Enum(),
			Key:  &waCommon.MessageKey{ID: proto.String("deleted")},
		},
	})
	dispatch("edited", now, &waE2E.Message{
		EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
			ProtocolMessage: &waE2E.ProtocolMessage{
				Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
				Key:           &waCommon.MessageKey{ID: proto.String("edited"), RemoteJID: proto.String(chat.String())},
				EditedMessage: &waE2E.Message{Conversation: proto.String("Text after edit")},
			},
		}},
	})
	adapter.Disconnect()

	reopened, err := NewAdapter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Disconnect()
	history, err := reopened.GetChatHistory(ctx, chat.String(), 30, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 {
		t.Fatalf("expected three messages in reloaded history, got %+v", history)
	}
	deleted, edited, editNotice := history[0], history[1], history[2]
	if deleted.ID != "deleted" || !deleted.IsRevoke || deleted.Body != "Text before deletion" {
		t.Errorf("deleted message was not preserved: %+v", deleted)
	}
	if edited.ID != "edited" || edited.Body != "Text after edit" {
		t.Errorf("edited message was not updated: %+v", edited)
	}
	if !editNotice.IsEdit || editNotice.QuotedID != "edited" || editNotice.QuotedText != "Text before edit" || editNotice.Body != "Text after edit" {
		t.Errorf("original edit text was not preserved: %+v", editNotice)
	}

	unreads, err := reopened.GetUnreadMessages(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(unreads) != 3 {
		t.Fatalf("expected three messages in reloaded unreads, got %+v", unreads)
	}
	if unreads[0].ID != "deleted" || !unreads[0].IsRevoke || unreads[0].Body != "Text before deletion" {
		t.Errorf("deleted unread message was not preserved: %+v", unreads[0])
	}
	if unreads[1].ID != "edited" || unreads[1].Body != "Text after edit" {
		t.Errorf("edited unread message was not updated: %+v", unreads[1])
	}
	if !unreads[2].IsEdit || unreads[2].QuotedID != "edited" || unreads[2].QuotedText != "Text before edit" || unreads[2].Body != "Text after edit" {
		t.Errorf("original unread edit text was not preserved: %+v", unreads[2])
	}
}

func TestExtractEditDetailsSecretEncryptedMessage(t *testing.T) {
	adapter := &Adapter{}

	// SecretEncryptedMessage for a 1-on-1 message edit
	sem := &waE2E.SecretEncryptedMessage{
		TargetMessageKey: &waCommon.MessageKey{
			ID:        proto.String("ORIG_1ON1"),
			RemoteJID: proto.String("123456789@s.whatsapp.net"),
		},
		SecretEncType: waE2E.SecretEncryptedMessage_MESSAGE_EDIT.Enum(),
	}

	evt := &events.Message{
		Message: &waE2E.Message{
			SecretEncryptedMessage: sem,
		},
	}

	tid, tchat, _, isEdit := adapter.extractEditDetails(evt)
	if !isEdit {
		t.Fatalf("Expected isEdit=true for SecretEncryptedMessage")
	}
	if tid != "ORIG_1ON1" {
		t.Fatalf("Expected targetID=ORIG_1ON1, got %s", tid)
	}
	if tchat != "123456789@s.whatsapp.net" {
		t.Fatalf("Expected targetChat=123456789@s.whatsapp.net, got %s", tchat)
	}
}

func TestDecryptSecretEditMessageFallback(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("sql.Open err: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE whatsmeow_message_secrets (
			our_jid TEXT,
			chat_jid TEXT,
			sender_jid TEXT,
			message_id TEXT,
			key BLOB,
			PRIMARY KEY (our_jid, chat_jid, sender_jid, message_id)
		);
	`)
	if err != nil {
		t.Fatalf("create table err: %v", err)
	}

	targetID := "TARGET_123"
	chatJID := "120363430194759319@g.us"
	senderLID := "202808741634244@lid"
	baseKey := []byte("01234567890123456789012345678901") // 32 bytes

	_, err = db.Exec("INSERT INTO whatsmeow_message_secrets (our_jid, chat_jid, sender_jid, message_id, key) VALUES (?, ?, ?, ?, ?)",
		"our_device@s.whatsapp.net", chatJID, senderLID, targetID, baseKey)
	if err != nil {
		t.Fatalf("insert err: %v", err)
	}

	// Prepare encrypted payload
	inner := &waE2E.Message{
		Conversation: proto.String("Decrypted fallback text!"),
	}
	plaintext, _ := proto.Marshal(inner)

	useCaseSecret := make([]byte, 0, len(targetID)+len(senderLID)+len(senderLID)+len("Message Edit"))
	useCaseSecret = append(useCaseSecret, targetID...)
	useCaseSecret = append(useCaseSecret, senderLID...)
	useCaseSecret = append(useCaseSecret, senderLID...)
	useCaseSecret = append(useCaseSecret, "Message Edit"...)
	derivedKey := hkdfutil.SHA256(baseKey, nil, useCaseSecret, 32)

	iv := []byte("123456789012") // 12 bytes
	ciphertext, err := gcmutil.Encrypt(derivedKey, iv, plaintext, nil)
	if err != nil {
		t.Fatalf("encrypt err: %v", err)
	}

	sem := &waE2E.SecretEncryptedMessage{
		TargetMessageKey: &waCommon.MessageKey{
			ID:        proto.String(targetID),
			RemoteJID: proto.String(chatJID),
		},
		EncIV:         iv,
		EncPayload:    ciphertext,
		SecretEncType: waE2E.SecretEncryptedMessage_MESSAGE_EDIT.Enum(),
	}

	evt := &events.Message{
		Info: types.MessageInfo{
			ID: "EDIT_STANZA_999",
			MessageSource: types.MessageSource{
				Chat:   types.NewJID("120363430194759319", "g.us"),
				Sender: types.NewJID("202808741634244", "lid"),
			},
		},
		Message: &waE2E.Message{
			SecretEncryptedMessage: sem,
		},
	}

	adapter := &Adapter{
		localDB: db,
	}

	decrypted := adapter.decryptSecretEditMessage(evt, sem, targetID)
	if decrypted == nil {
		t.Fatalf("Expected decrypted message, got nil")
	}

	body, _, ok := extractMessageContent(decrypted)
	if !ok || body != "Decrypted fallback text!" {
		t.Fatalf("Expected 'Decrypted fallback text!', got %q (ok=%v)", body, ok)
	}
}

func TestAdapterMuteLifecycle(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("sql.Open err: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE whatsmeow_chat_settings (
			our_jid TEXT,
			chat_jid TEXT,
			muted_until INTEGER,
			pinned BOOLEAN,
			archived BOOLEAN,
			PRIMARY KEY (our_jid, chat_jid)
		);
	`)
	if err != nil {
		t.Fatalf("create table err: %v", err)
	}

	futureMute := time.Now().Add(1 * time.Hour).Unix()
	_, err = db.Exec(`
		INSERT INTO whatsmeow_chat_settings (our_jid, chat_jid, muted_until) VALUES
		('our@s.whatsapp.net', '120363001@g.us', -1),
		('our@s.whatsapp.net', '120363002@g.us', ?),
		('our@s.whatsapp.net', '120363003@g.us', 1000);
	`, futureMute)
	if err != nil {
		t.Fatalf("insert err: %v", err)
	}

	adapter := &Adapter{
		localDB: db,
	}

	if adapter.IsChatMuted("120363001@g.us") {
		t.Errorf("Before loadMutedChats, chat should not be loaded")
	}

	adapter.loadMutedChats()

	if !adapter.IsChatMuted("120363001@g.us") {
		t.Errorf("Expected 120363001@g.us to be muted forever")
	}
	if !adapter.IsChatMuted("120363002@g.us") {
		t.Errorf("Expected 120363002@g.us to be muted for 1 hour")
	}
	if adapter.IsChatMuted("120363003@g.us") {
		t.Errorf("Expected 120363003@g.us to be expired mute (timestamp 1000)")
	}

	mutedMap := adapter.GetMutedChats()
	if !mutedMap["120363001@g.us"] || !mutedMap["120363002@g.us"] {
		t.Errorf("Expected mutedMap to contain active mutes, got: %v", mutedMap)
	}
}

func TestPrepareOutgoingMessage(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("failed to open test sqlite: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`CREATE TABLE watui_chat_ephemeral (
		chat_id TEXT PRIMARY KEY,
		timer INTEGER NOT NULL DEFAULT 0,
		setting_timestamp INTEGER NOT NULL DEFAULT 0
	);`)
	if err != nil {
		t.Fatalf("failed to create table: %v", err)
	}

	adapter := &Adapter{
		localDB:            db,
		ephemeralTimers:    make(map[string]uint32),
		ephemeralSettingTS: make(map[string]int64),
	}

	ephemeralJID := types.NewJID("111222333", types.DefaultUserServer)
	adapter.updateChatEphemeralTimer(ephemeralJID.String(), 86400, 1700000000)

	normalJID := types.NewJID("999888777", types.DefaultUserServer)

	ctx := context.Background()

	// 1. Plain Conversation should be wrapped and converted to ExtendedTextMessage with Expiration
	plainMsg := &waE2E.Message{
		Conversation: proto.String("Disappearing message text"),
	}
	preparedPlain := adapter.prepareOutgoingMessage(ctx, ephemeralJID, plainMsg)
	if preparedPlain == nil || preparedPlain.EphemeralMessage == nil {
		t.Fatalf("Expected EphemeralMessage wrapper for plain message")
	}
	innerPlain := preparedPlain.EphemeralMessage.Message
	if innerPlain.ExtendedTextMessage == nil {
		t.Fatalf("Expected Conversation to be converted to ExtendedTextMessage")
	}
	if innerPlain.ExtendedTextMessage.GetText() != "Disappearing message text" {
		t.Errorf("Expected text 'Disappearing message text', got %q", innerPlain.ExtendedTextMessage.GetText())
	}
	ci := innerPlain.ExtendedTextMessage.ContextInfo
	if ci == nil || ci.GetExpiration() != 86400 {
		t.Errorf("Expected Expiration 86400, got %v", ci)
	}
	if ci.GetEphemeralSettingTimestamp() != 1700000000 {
		t.Errorf("Expected EphemeralSettingTimestamp 1700000000, got %v", ci.GetEphemeralSettingTimestamp())
	}
	if ci.DisappearingMode == nil || ci.DisappearingMode.GetInitiator() != waE2E.DisappearingMode_CHANGED_IN_CHAT {
		t.Errorf("Expected DisappearingMode CHANGED_IN_CHAT, got %v", ci.DisappearingMode)
	}
	if !ci.DisappearingMode.GetInitiatedByMe() {
		t.Errorf("Expected DisappearingMode InitiatedByMe true")
	}

	// 2. ExtendedTextMessage with quote/mention should preserve fields and add Expiration
	extMsg := &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String("Quoting a message"),
			ContextInfo: &waE2E.ContextInfo{
				StanzaID: proto.String("ORIG_STANZA_123"),
			},
		},
	}
	preparedExt := adapter.prepareOutgoingMessage(ctx, ephemeralJID, extMsg)
	if preparedExt == nil || preparedExt.EphemeralMessage == nil {
		t.Fatalf("Expected EphemeralMessage wrapper for extended message")
	}
	innerExt := preparedExt.EphemeralMessage.Message
	if innerExt.ExtendedTextMessage.ContextInfo.GetStanzaID() != "ORIG_STANZA_123" {
		t.Errorf("Expected StanzaID preserved, got %q", innerExt.ExtendedTextMessage.ContextInfo.GetStanzaID())
	}
	if innerExt.ExtendedTextMessage.ContextInfo.GetExpiration() != 86400 {
		t.Errorf("Expected Expiration 86400, got %d", innerExt.ExtendedTextMessage.ContextInfo.GetExpiration())
	}

	// 3. Media message (ImageMessage) should have ContextInfo.Expiration and Ephemeral wrapper
	imgMsg := &waE2E.Message{
		ImageMessage: &waE2E.ImageMessage{
			Caption:  proto.String("Photo caption"),
			Mimetype: proto.String("image/jpeg"),
		},
	}
	preparedImg := adapter.prepareOutgoingMessage(ctx, ephemeralJID, imgMsg)
	if preparedImg == nil || preparedImg.EphemeralMessage == nil {
		t.Fatalf("Expected EphemeralMessage wrapper for image message")
	}
	innerImg := preparedImg.EphemeralMessage.Message
	if innerImg.ImageMessage.ContextInfo == nil || innerImg.ImageMessage.ContextInfo.GetExpiration() != 86400 {
		t.Errorf("Expected ImageMessage ContextInfo.Expiration 86400, got %v", innerImg.ImageMessage.ContextInfo)
	}

	// 4. Non-ephemeral chat should return unmodified message without Ephemeral wrapper
	normalMsg := &waE2E.Message{
		Conversation: proto.String("Regular non-ephemeral message"),
	}
	preparedNormal := adapter.prepareOutgoingMessage(ctx, normalJID, normalMsg)
	if preparedNormal.EphemeralMessage != nil {
		t.Errorf("Did not expect EphemeralMessage for normal chat")
	}
	if preparedNormal.GetConversation() != "Regular non-ephemeral message" {
		t.Errorf("Expected unmodified message for normal chat")
	}

	// 5. Already wrapped EphemeralMessage should not be double-wrapped
	alreadyWrapped := &waE2E.Message{
		EphemeralMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{
				Conversation: proto.String("Already wrapped"),
			},
		},
	}
	preparedWrapped := adapter.prepareOutgoingMessage(ctx, ephemeralJID, alreadyWrapped)
	if preparedWrapped != alreadyWrapped {
		t.Errorf("Expected already wrapped message to be returned as-is")
	}
}

func TestEphemeralTimerManagementAndEvents(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("failed to open test sqlite: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`CREATE TABLE watui_chat_ephemeral (
		chat_id TEXT PRIMARY KEY,
		timer INTEGER NOT NULL DEFAULT 0,
		setting_timestamp INTEGER NOT NULL DEFAULT 0
	);`)
	if err != nil {
		t.Fatalf("failed to create table: %v", err)
	}

	adapter := &Adapter{
		localDB:            db,
		ephemeralTimers:    make(map[string]uint32),
		ephemeralSettingTS: make(map[string]int64),
	}

	var notifiedChat string
	var notifiedTimer uint32
	adapter.OnChatEphemeral(func(chatID string, timer uint32) {
		notifiedChat = chatID
		notifiedTimer = timer
	})

	// 1. Update timer to 24h
	testChat := "447123456789@s.whatsapp.net"
	adapter.updateChatEphemeralTimer(testChat, 86400, 1690000000)

	if notifiedChat != testChat || notifiedTimer != 86400 {
		t.Errorf("Expected OnChatEphemeral notification (chat: %s, timer: 86400), got (%s, %d)", testChat, notifiedChat, notifiedTimer)
	}

	if tSec := adapter.GetChatEphemeralTimer(testChat); tSec != 86400 {
		t.Errorf("Expected GetChatEphemeralTimer %d, got %d", 86400, tSec)
	}

	// AD / device-specific JID should resolve to the same timer
	testChatAD := "447123456789:12@s.whatsapp.net"
	if tSec := adapter.GetChatEphemeralTimer(testChatAD); tSec != 86400 {
		t.Errorf("Expected AD JID to resolve to 86400, got %d", tSec)
	}

	ephMap := adapter.GetEphemeralChats()
	if ephMap[testChat] != 86400 {
		t.Errorf("Expected GetEphemeralChats to contain %s: 86400, got %v", testChat, ephMap)
	}

	// Verify persistence in SQLite
	var dbTimer uint32
	var dbTS int64
	err = db.QueryRow("SELECT timer, setting_timestamp FROM watui_chat_ephemeral WHERE chat_id = ?", testChat).Scan(&dbTimer, &dbTS)
	if err != nil || dbTimer != 86400 || dbTS != 1690000000 {
		t.Errorf("Expected SQLite row (86400, 1690000000), got (%d, %d, err: %v)", dbTimer, dbTS, err)
	}

	// 2. Turning off ephemeral (timer = 0)
	adapter.updateChatEphemeralTimer(testChat, 0, 1690000001)
	if notifiedTimer != 0 {
		t.Errorf("Expected OnChatEphemeral notification with timer 0, got %d", notifiedTimer)
	}
	if tSec := adapter.GetChatEphemeralTimer(testChat); tSec != 0 {
		t.Errorf("Expected GetChatEphemeralTimer 0 after turning off, got %d", tSec)
	}

	// 3. Test handleEvent with ProtocolMessage EPHEMERAL_SETTING
	protoEvt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat: types.NewJID("group123", types.GroupServer),
			},
			Timestamp: time.Unix(1705000000, 0),
		},
		Message: &waE2E.Message{
			ProtocolMessage: &waE2E.ProtocolMessage{
				Type:                      waE2E.ProtocolMessage_EPHEMERAL_SETTING.Enum(),
				EphemeralExpiration:       proto.Uint32(604800), // 7 days
				EphemeralSettingTimestamp: proto.Int64(1705000000),
			},
		},
	}
	adapter.handleEvent(protoEvt)
	if tSec := adapter.GetChatEphemeralTimer("group123@g.us"); tSec != 604800 {
		t.Errorf("Expected Group ephemeral timer 604800 from ProtocolMessage, got %d", tSec)
	}

	// 4. Test handleEvent with GroupInfo
	groupInfoEvt := &events.GroupInfo{
		JID: types.NewJID("group456", types.GroupServer),
		Ephemeral: &types.GroupEphemeral{
			IsEphemeral:       true,
			DisappearingTimer: 7776000, // 90 days
		},
		Timestamp: time.Unix(1706000000, 0),
	}
	adapter.handleEvent(groupInfoEvt)
	if tSec := adapter.GetChatEphemeralTimer("group456@g.us"); tSec != 7776000 {
		t.Errorf("Expected Group ephemeral timer 7776000 from GroupInfo, got %d", tSec)
	}
}

func TestEphemeralLIDPhoneResolutionAndHistoryFallback(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("failed to open test sqlite: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE watui_chat_ephemeral (
			chat_id TEXT PRIMARY KEY,
			timer INTEGER NOT NULL DEFAULT 0,
			setting_timestamp INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE whatsmeow_lid_map (
			lid TEXT PRIMARY KEY,
			pn TEXT NOT NULL
		);
		CREATE TABLE watui_messages (
			id TEXT PRIMARY KEY,
			chat_id TEXT,
			sender TEXT,
			timestamp INTEGER,
			raw_message BLOB
		);
	`)
	if err != nil {
		t.Fatalf("failed to create tables: %v", err)
	}

	_, _ = db.Exec(`INSERT INTO whatsmeow_lid_map (lid, pn) VALUES ('202808741634244', '919635706699')`)

	adapter := &Adapter{
		localDB:            db,
		ephemeralTimers:    make(map[string]uint32),
		ephemeralSettingTS: make(map[string]int64),
	}

	// 1. Test updating via LID resolves to Phone
	adapter.updateChatEphemeralTimer("202808741634244@lid", 86400, 1791359305)

	phoneJID := "919635706699@s.whatsapp.net"
	lidJID := "202808741634244@lid"

	if timer := adapter.GetChatEphemeralTimer(phoneJID); timer != 86400 {
		t.Errorf("Expected Phone JID %s to resolve to timer 86400, got %d", phoneJID, timer)
	}
	if timer := adapter.GetChatEphemeralTimer(lidJID); timer != 86400 {
		t.Errorf("Expected LID JID %s to resolve to timer 86400, got %d", lidJID, timer)
	}

	// Verify both stored in SQLite
	var count int
	_ = db.QueryRow("SELECT COUNT(*) FROM watui_chat_ephemeral WHERE timer = 86400").Scan(&count)
	if count < 2 {
		t.Errorf("Expected at least 2 rows in watui_chat_ephemeral, got %d", count)
	}

	// 2. Test chat history fallback
	// Clear memory and DB ephemeral tables
	adapter.ephemeralMu.Lock()
	adapter.ephemeralTimers = make(map[string]uint32)
	adapter.ephemeralSettingTS = make(map[string]int64)
	adapter.ephemeralMu.Unlock()
	_, _ = db.Exec("DELETE FROM watui_chat_ephemeral")

	// Store an incoming message in history with ephemeral context info under LID
	historyMsg := &waE2E.Message{
		Conversation: proto.String("Hello with disappearing mode"),
	}
	ctxInfo := &waE2E.ContextInfo{
		Expiration:                proto.Uint32(86400),
		EphemeralSettingTimestamp: proto.Int64(1791359305),
	}
	historyMsg = &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text:        historyMsg.Conversation,
			ContextInfo: ctxInfo,
		},
	}
	rawBytes, _ := proto.Marshal(historyMsg)
	_, err = db.Exec("INSERT INTO watui_messages (id, chat_id, sender, timestamp, raw_message) VALUES (?, ?, ?, ?, ?)",
		"HIST_MSG_1", lidJID, lidJID, 1791359305, rawBytes)
	if err != nil {
		t.Fatalf("failed to insert history message: %v", err)
	}

	// Query via Phone JID - should scan history via LID mapping and find the timer
	timerFound := adapter.GetChatEphemeralTimer(phoneJID)
	if timerFound != 86400 {
		t.Errorf("Expected history fallback to find timer 86400 for %s, got %d", phoneJID, timerFound)
	}

	// Verify it auto-populated memory and SQLite
	if timerMem := adapter.ephemeralTimers[phoneJID]; timerMem != 86400 {
		t.Errorf("Expected timer to be cached in memory, got %d", timerMem)
	}
}

func TestMessageReceiptsAndPresence(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("failed to open memory db: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE watui_messages (
			id TEXT PRIMARY KEY,
			chat_id TEXT NOT NULL,
			chat_name TEXT,
			sender TEXT NOT NULL,
			sender_name TEXT,
			timestamp INTEGER NOT NULL,
			body TEXT,
			type TEXT,
			is_from_me BOOLEAN,
			quoted_id TEXT,
			quoted_text TEXT,
			quoted_sender TEXT,
			quoted_chat_id TEXT,
			quoted_chat_name TEXT,
			is_edit BOOLEAN,
			raw_message BLOB,
			status TEXT
		);
		CREATE TABLE watui_message_receipts (
			message_id TEXT NOT NULL,
			chat_id TEXT NOT NULL,
			user_jid TEXT NOT NULL,
			user_name TEXT,
			receipt_type TEXT NOT NULL,
			timestamp INTEGER NOT NULL,
			PRIMARY KEY (message_id, user_jid, receipt_type)
		);
	`)
	if err != nil {
		t.Fatalf("failed to create tables: %v", err)
	}

	adapter := &Adapter{
		localDB:   db,
		presences: make(map[string]domain.UserPresence),
	}

	// 1. Test presence caching and notifyPresence
	var presenceEvt domain.UserPresence
	adapter.OnPresence(func(p domain.UserPresence) {
		presenceEvt = p
	})

	now := time.Now().Truncate(time.Second)
	adapter.notifyPresence(domain.UserPresence{
		JID:      "alice@s.whatsapp.net",
		IsOnline: true,
	})

	p, ok := adapter.GetUserPresence("alice@s.whatsapp.net")
	if !ok || !p.IsOnline {
		t.Errorf("Expected alice to be online, got %+v", p)
	}
	if presenceEvt.JID != "alice@s.whatsapp.net" || !presenceEvt.IsOnline {
		t.Errorf("Expected presence event for alice, got %+v", presenceEvt)
	}

	// Offline presence with last seen
	adapter.notifyPresence(domain.UserPresence{
		JID:      "alice@s.whatsapp.net",
		IsOnline: false,
		LastSeen: now,
	})
	p, _ = adapter.GetUserPresence("alice@s.whatsapp.net")
	if p.IsOnline || !p.LastSeen.Equal(now) {
		t.Errorf("Expected alice to be offline with last seen %v, got %+v", now, p)
	}

	// 2. Test receipts recording and GetMessageReceipts
	var receiptEvtMsgIDs []string
	adapter.OnReceipt(func(chatID string, msgIDs []string, receiptType string, ts time.Time) {
		receiptEvtMsgIDs = msgIDs
	})

	t1 := now.Add(-10 * time.Second)
	t2 := now

	// Insert sent message into watui_messages
	_, err = db.Exec("INSERT INTO watui_messages (id, chat_id, sender, timestamp, status, is_from_me) VALUES (?, ?, ?, ?, ?, ?)",
		"M1", "group@g.us", "me@s.whatsapp.net", t1.Unix(), "sent", 1)
	if err != nil {
		t.Fatalf("failed to insert test message: %v", err)
	}

	// Record delivery to Bob
	adapter.recordMessageReceipt("M1", "group@g.us", "bob@s.whatsapp.net", "Bob", "delivered", t1)
	adapter.notifyReceipt("group@g.us", []string{"M1"}, "delivered", t1)
	if len(receiptEvtMsgIDs) == 0 || receiptEvtMsgIDs[0] != "M1" {
		t.Errorf("Expected receipt listener called for M1, got %v", receiptEvtMsgIDs)
	}

	// Record read by Bob
	adapter.recordMessageReceipt("M1", "group@g.us", "bob@s.whatsapp.net", "Bob", "read", t2)

	// Record delivery to Charlie
	adapter.recordMessageReceipt("M1", "group@g.us", "charlie@s.whatsapp.net", "Charlie", "delivered", t2)

	details, err := adapter.GetMessageReceipts(context.Background(), "group@g.us", "M1")
	if err != nil {
		t.Fatalf("GetMessageReceipts failed: %v", err)
	}

	if details.MessageID != "M1" {
		t.Errorf("Expected MessageID M1, got %s", details.MessageID)
	}
	if len(details.Read) != 1 || details.Read[0].UserName != "Bob" {
		t.Errorf("Expected 1 read recipient (Bob), got %+v", details.Read)
	}
	if len(details.Delivered) != 2 {
		t.Errorf("Expected 2 delivered recipients, got %d (%+v)", len(details.Delivered), details.Delivered)
	}
}

func TestHistorySyncArchivedChats(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open sqlite: %v", err)
	}
	defer db.Close()

	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS whatsmeow_chat_settings (
		our_jid TEXT,
		chat_jid TEXT,
		muted_until INTEGER,
		pinned BOOLEAN,
		archived BOOLEAN,
		PRIMARY KEY (our_jid, chat_jid)
	);`)
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS watui_unread_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		chat_name TEXT,
		sender TEXT NOT NULL,
		sender_name TEXT,
		timestamp INTEGER NOT NULL,
		body TEXT NOT NULL,
		type TEXT NOT NULL,
		is_from_me BOOLEAN NOT NULL,
		quoted_id TEXT,
		quoted_text TEXT,
		quoted_sender TEXT,
		quoted_chat_id TEXT,
		quoted_chat_name TEXT,
		is_edit BOOLEAN,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN,
		raw_message BLOB
	);`)
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS watui_messages (
		id TEXT PRIMARY KEY,
		chat_id TEXT NOT NULL,
		chat_name TEXT,
		sender TEXT NOT NULL,
		sender_name TEXT,
		timestamp INTEGER NOT NULL,
		body TEXT NOT NULL,
		type TEXT NOT NULL,
		is_from_me BOOLEAN NOT NULL,
		quoted_id TEXT,
		quoted_text TEXT,
		quoted_sender TEXT,
		quoted_chat_id TEXT,
		quoted_chat_name TEXT,
		is_edit BOOLEAN,
		is_revoke BOOLEAN,
		is_view_once BOOLEAN,
		raw_message BLOB,
		status TEXT
	);`)

	adapter := &Adapter{
		localDB:       db,
		appConfig:     &config.Config{},
		archivedChats: make(map[string]bool),
	}

	archivedChatID := "123456789@s.whatsapp.net"
	normalChatID := "987654321@s.whatsapp.net"

	var unreadNotified []string
	adapter.OnMessage(func(m domain.Message) {
		unreadNotified = append(unreadNotified, m.ChatID)
	})

	// Construct HistorySync event with an archived chat and a normal chat
	evt := &events.HistorySync{
		Data: &waHistorySync.HistorySync{
			Conversations: []*waHistorySync.Conversation{
				{
					ID:       proto.String(archivedChatID),
					Archived: proto.Bool(true),
					Messages: []*waHistorySync.HistorySyncMsg{
						{
							Message: &waWeb.WebMessageInfo{
								Message: &waE2E.Message{
									Conversation: proto.String("Secret archived message"),
								},
							},
						},
					},
				},
				{
					ID:       proto.String(normalChatID),
					Archived: proto.Bool(false),
					Messages: []*waHistorySync.HistorySyncMsg{
						{
							Message: &waWeb.WebMessageInfo{
								Message: &waE2E.Message{
									Conversation: proto.String("Normal unread message"),
								},
							},
						},
					},
				},
			},
		},
	}

	adapter.handleEvent(evt)

	// Check IsChatArchived
	if !adapter.IsChatArchived(archivedChatID) {
		t.Errorf("Expected archivedChatID %s to be archived, got false", archivedChatID)
	}
	if adapter.IsChatArchived(normalChatID) {
		t.Errorf("Expected normalChatID %s to NOT be archived, got true", normalChatID)
	}
}

func TestEventsArchiveHandling(t *testing.T) {
	adapter := &Adapter{
		archivedChats: make(map[string]bool),
	}

	targetJID := types.NewJID("111222333", "s.whatsapp.net")

	var notifiedChat string
	var notifiedArchived bool
	var notifyCount int
	adapter.OnChatArchived(func(chatID string, archived bool) {
		notifiedChat = chatID
		notifiedArchived = archived
		notifyCount++
	})

	// 1. Archive event (true)
	evtTrue := &events.Archive{
		JID: targetJID,
		Action: &waSyncAction.ArchiveChatAction{
			Archived: proto.Bool(true),
		},
	}
	adapter.handleEvent(evtTrue)

	if !adapter.IsChatArchived(targetJID.String()) {
		t.Errorf("Expected %s to be archived after Archive(true) event", targetJID.String())
	}
	if notifyCount == 0 || notifiedChat != targetJID.String() || !notifiedArchived {
		t.Errorf("Expected OnChatArchived(%s, true), got count=%d, chat=%s, arch=%v", targetJID.String(), notifyCount, notifiedChat, notifiedArchived)
	}

	// 2. Archive event (false)
	evtFalse := &events.Archive{
		JID: targetJID,
		Action: &waSyncAction.ArchiveChatAction{
			Archived: proto.Bool(false),
		},
	}
	adapter.handleEvent(evtFalse)

	if adapter.IsChatArchived(targetJID.String()) {
		t.Errorf("Expected %s to NOT be archived after Archive(false) event", targetJID.String())
	}
	if notifyCount < 2 || notifiedChat != targetJID.String() || notifiedArchived {
		t.Errorf("Expected OnChatArchived(%s, false), got count=%d, chat=%s, arch=%v", targetJID.String(), notifyCount, notifiedChat, notifiedArchived)
	}
}

func TestBiDirectionalLIDArchiveLookup(t *testing.T) {
	adapter := &Adapter{
		archivedChats: make(map[string]bool),
		lidMapCache: map[string]string{
			"lid_user_99": "919999999999",
		},
		lidMapCachedAt: time.Now(),
	}

	phoneChat := "919999999999@s.whatsapp.net"
	lidChat := "lid_user_99@lid"

	// Archive via phone JID
	adapter.archivedMu.Lock()
	adapter.archivedChats[phoneChat] = true
	adapter.archivedMu.Unlock()

	// Should be recognized by both phone and LID
	if !adapter.IsChatArchived(phoneChat) {
		t.Errorf("Expected phoneChat %s to be archived", phoneChat)
	}
	if !adapter.IsChatArchived(lidChat) {
		t.Errorf("Expected lidChat %s to be archived via reverse lookup", lidChat)
	}
}

func TestSyncAppStateWhenNotLoggedIn(t *testing.T) {
	// Adapter with no logged-in client
	adapter := &Adapter{
		currentStatus: domain.StatusWaitingQR,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := adapter.SyncAppStateRelaxed(ctx, appstate.WAPatchRegularLow); err == nil {
		t.Errorf("expected error when calling SyncAppStateRelaxed while not logged in, got nil")
	}

	if err := adapter.FetchAppStateCollection(ctx, appstate.WAPatchRegularLow, false); err == nil {
		t.Errorf("expected error when calling FetchAppStateCollection while not logged in, got nil")
	}

	if err := adapter.Sync(ctx); err != nil {
		t.Errorf("expected nil when calling Sync while not logged in, got: %v", err)
	}

	// Connected event when not logged in must NOT overwrite StatusWaitingQR
	adapter.handleEvent(&events.Connected{})
	if adapter.currentStatus != domain.StatusWaitingQR {
		t.Errorf("expected currentStatus to remain StatusWaitingQR, got %v", adapter.currentStatus)
	}
}

func TestLoadArchivedChatsConcurrentAccessAndEvents(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE whatsmeow_chat_settings (
			our_jid TEXT,
			chat_jid TEXT PRIMARY KEY,
			archived INTEGER
		);
		CREATE TABLE whatsmeow_lid_map (
			lid TEXT PRIMARY KEY,
			pn TEXT
		);
	`)
	if err != nil {
		t.Fatalf("failed to create tables: %v", err)
	}
	for i := 0; i < 40; i++ {
		_, _ = db.Exec("INSERT INTO whatsmeow_chat_settings (our_jid, chat_jid, archived) VALUES (?, ?, ?)",
			"me@s.whatsapp.net", fmt.Sprintf("10000000%02d@s.whatsapp.net", i), i%2)
	}

	adapter := &Adapter{
		localDB:       db,
		archivedChats: make(map[string]bool),
		ctx:           context.Background(),
	}
	adapter.OnChatArchived(func(chatID string, archived bool) {
		// Ensure callbacks do not deadlock even when reading archive state
		_ = adapter.IsChatArchived(chatID)
	})

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				adapter.loadArchivedChats()
				archivedFlag := (i+worker)%2 == 0
				adapter.handleEvent(&events.Archive{
					JID: types.NewJID(fmt.Sprintf("10000000%02d", i%40), types.DefaultUserServer),
					Action: &waSyncAction.ArchiveChatAction{
						Archived: &archivedFlag,
					},
				})
				_ = adapter.IsChatArchived("1000000001@s.whatsapp.net")
				_ = adapter.GetArchivedChats()
			}
		}(g)
	}
	wg.Wait()
}

func TestPairSuccessWaitsForConnected(t *testing.T) {
	adapter := &Adapter{
		currentStatus: domain.StatusWaitingQR,
		ctx:           context.Background(),
	}
	var statuses []domain.ConnectionStatus
	adapter.OnStatus(func(s domain.ConnectionStatus) {
		statuses = append(statuses, s)
	})

	adapter.handleEvent(&events.PairSuccess{})
	if adapter.currentStatus != domain.StatusConnecting {
		t.Fatalf("expected StatusConnecting after PairSuccess (awaiting post-515 Connected), got %v", adapter.currentStatus)
	}
	if len(statuses) == 0 || statuses[len(statuses)-1] != domain.StatusConnecting {
		t.Fatalf("expected last status notification to be StatusConnecting, got %v", statuses)
	}
}

func TestClientOutdatedUpdatesConnectionStatus(t *testing.T) {
	adapter := &Adapter{currentStatus: domain.StatusConnecting}
	var status domain.ConnectionStatus
	adapter.OnStatus(func(s domain.ConnectionStatus) {
		status = s
	})

	adapter.handleEvent(&events.ClientOutdated{})
	if status != domain.StatusClientOutdated || adapter.currentStatus != domain.StatusClientOutdated {
		t.Fatalf("expected client outdated status, got notification %q and adapter status %q", status, adapter.currentStatus)
	}
}

func TestIsViewOnceMessage(t *testing.T) {
	trueVal := true
	cases := []struct {
		name string
		msg  *waE2E.Message
		want bool
	}{
		{
			name: "ViewOnceMessage wrapper",
			msg: &waE2E.Message{
				ViewOnceMessage: &waE2E.FutureProofMessage{
					Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}},
				},
			},
			want: true,
		},
		{
			name: "ViewOnceMessageV2 wrapper",
			msg: &waE2E.Message{
				ViewOnceMessageV2: &waE2E.FutureProofMessage{
					Message: &waE2E.Message{VideoMessage: &waE2E.VideoMessage{}},
				},
			},
			want: true,
		},
		{
			name: "ImageMessage ViewOnce flag",
			msg: &waE2E.Message{
				ImageMessage: &waE2E.ImageMessage{ViewOnce: &trueVal},
			},
			want: true,
		},
		{
			name: "AudioMessage ViewOnce flag inside EphemeralMessage",
			msg: &waE2E.Message{
				EphemeralMessage: &waE2E.FutureProofMessage{
					Message: &waE2E.Message{
						AudioMessage: &waE2E.AudioMessage{ViewOnce: &trueVal},
					},
				},
			},
			want: true,
		},
		{
			name: "regular image",
			msg: &waE2E.Message{
				ImageMessage: &waE2E.ImageMessage{},
			},
			want: false,
		},
		{
			name: "nil message",
			msg:  nil,
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isViewOnceMessage(tc.msg); got != tc.want {
				t.Errorf("isViewOnceMessage() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestUndecryptableViewOnceMessage(t *testing.T) {
	adapter := &Adapter{
		contactsByJID: map[string]string{
			"1234567890@s.whatsapp.net": "Alice",
		},
	}
	var got []domain.Message
	adapter.OnMessage(func(m domain.Message) {
		got = append(got, m)
	})

	chatJID := types.NewJID("1234567890", types.DefaultUserServer)
	ts := time.Now().Truncate(time.Second)

	// 1. Unavailable view_once event -> emitted with IsViewOnce=true
	adapter.handleEvent(&events.UndecryptableMessage{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:   chatJID,
				Sender: chatJID,
			},
			ID:        "VO_UNAVAIL_1",
			Timestamp: ts,
			PushName:  "Alice",
		},
		IsUnavailable:   true,
		UnavailableType: events.UnavailableTypeViewOnce,
	})
	if len(got) != 1 {
		t.Fatalf("expected 1 message for unavailable view_once, got %d", len(got))
	}
	if !got[0].IsViewOnce || got[0].ID != "VO_UNAVAIL_1" {
		t.Errorf("unexpected view-once message: %+v", got[0])
	}
	if got[0].Body == "" {
		t.Errorf("expected informative body for unavailable view-once message")
	}

	// 2. Non-view-once unavailable event -> ignored
	adapter.handleEvent(&events.UndecryptableMessage{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:   chatJID,
				Sender: chatJID,
			},
			ID:        "OTHER_UNAVAIL",
			Timestamp: ts,
		},
		IsUnavailable:   true,
		UnavailableType: events.UnavailableTypeSenderDrop,
	})
	if len(got) != 1 {
		t.Fatalf("expected non-view-once unavailable message to be ignored, got %d", len(got))
	}

	// 3. *events.Message with evt.IsViewOnce=true and empty inner payload -> emitted with IsViewOnce=true
	dMsg, ok := adapter.extractDomainMessage(&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:   chatJID,
				Sender: chatJID,
			},
			ID:        "VO_EMPTY_1",
			Timestamp: ts,
			PushName:  "Alice",
		},
		Message:    &waE2E.Message{},
		IsViewOnce: true,
	})
	if !ok || !dMsg.IsViewOnce || dMsg.Body == "" {
		t.Fatalf("expected view-once placeholder from empty evt.IsViewOnce message, got ok=%v msg=%+v", ok, dMsg)
	}

	// 4. History sync (extractWebMessage) with ViewOnceMessageV2 containing empty inner payload -> emitted with placeholder
	msgID := "VO_HIST_1"
	msgTs := uint64(ts.Unix())
	webDomainMsg, webOK := adapter.extractWebMessage(chatJID.String(), &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			ID: &msgID,
		},
		MessageTimestamp: &msgTs,
		Message: &waE2E.Message{
			ViewOnceMessageV2: &waE2E.FutureProofMessage{
				Message: &waE2E.Message{},
			},
		},
	})
	if !webOK || !webDomainMsg.IsViewOnce || webDomainMsg.Body != "(open on phone to view)" {
		t.Fatalf("expected history sync view-once placeholder, got ok=%v msg=%+v", webOK, webDomainMsg)
	}

	// 5. Unavailable view_once with @lid JID + SenderAlt fallback -> resolves to phone JID
	lidJID := types.NewJID("9988776655", types.HiddenUserServer)
	adapter.handleEvent(&events.UndecryptableMessage{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:      lidJID,
				Sender:    lidJID,
				SenderAlt: chatJID,
			},
			ID:        "VO_LID_1",
			Timestamp: ts,
		},
		IsUnavailable:   true,
		UnavailableType: events.UnavailableTypeViewOnce,
	})
	if len(got) != 2 || got[1].ChatID != chatJID.String() || !got[1].IsViewOnce {
		t.Fatalf("expected @lid view-once to resolve via SenderAlt to %s, got %+v", chatJID.String(), got)
	}

	// 6. Stripped view-once ImageMessage without DirectPath/URL -> falls back to phone-only placeholder
	trueVal := true
	strippedMsg, strippedOK := adapter.extractDomainMessage(&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chatJID, Sender: chatJID},
			ID:            "VO_STRIPPED_1",
			Timestamp:     ts,
		},
		Message: &waE2E.Message{
			ImageMessage: &waE2E.ImageMessage{ViewOnce: &trueVal},
		},
		IsViewOnce: true,
	})
	if !strippedOK || !strippedMsg.IsViewOnce || strippedMsg.Type != domain.MessageTypeText || strippedMsg.Body != "(open on phone to view)" {
		t.Fatalf("expected stripped view-once image to fall back cleanly, got ok=%v msg=%+v", strippedOK, strippedMsg)
	}
}

func TestPrivateReplyContextInfoAndPersistence(t *testing.T) {
	localDB, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatalf("Failed to open in-memory db: %v", err)
	}
	defer func() { _ = localDB.Close() }()

	_, err = localDB.Exec(`
		CREATE TABLE IF NOT EXISTS watui_groups (
			jid TEXT PRIMARY KEY,
			name TEXT,
			addressing_mode TEXT
		);
		CREATE TABLE IF NOT EXISTS watui_messages (
			id TEXT PRIMARY KEY,
			chat_id TEXT NOT NULL,
			chat_name TEXT,
			sender TEXT NOT NULL,
			sender_name TEXT,
			timestamp INTEGER NOT NULL,
			body TEXT,
			type TEXT,
			is_from_me BOOLEAN,
			quoted_id TEXT,
			quoted_text TEXT,
			quoted_sender TEXT,
			quoted_chat_id TEXT,
			quoted_chat_name TEXT,
			is_edit BOOLEAN,
			is_revoke BOOLEAN,
			is_view_once BOOLEAN,
			raw_message BLOB,
			status TEXT
		);
		CREATE TABLE IF NOT EXISTS watui_unread_messages (
			id TEXT PRIMARY KEY,
			chat_id TEXT NOT NULL,
			chat_name TEXT,
			sender TEXT NOT NULL,
			sender_name TEXT,
			timestamp INTEGER NOT NULL,
			body TEXT,
			type TEXT,
			is_from_me BOOLEAN,
			quoted_id TEXT,
			quoted_text TEXT,
			quoted_sender TEXT,
			quoted_chat_id TEXT,
			quoted_chat_name TEXT,
			is_edit BOOLEAN,
			is_revoke BOOLEAN,
			is_view_once BOOLEAN,
			raw_message BLOB
		);`)
	if err != nil {
		t.Fatalf("Failed to create tables: %v", err)
	}

	persistTrue := true
	adapter := &Adapter{
		localDB: localDB,
		appConfig: &config.Config{
			PersistChatHistory:   &persistTrue,
			CycleMsgCountPerChat: 30,
		},
	}

	groupJID := "120363000111222333@g.us"
	senderJID := "15551234567:2@s.whatsapp.net"
	dmJID := types.NewJID("15551234567", types.DefaultUserServer)

	_, err = localDB.Exec(`INSERT INTO watui_groups (jid, name) VALUES (?, ?)`, groupJID, "Design Team")
	if err != nil {
		t.Fatalf("failed to seed watui_groups: %v", err)
	}

	// 1. Outgoing ContextInfo includes RemoteJID + cleaned Participant for private reply
	ctxInfo := adapter.buildOutgoingContextInfo(context.Background(), dmJID.String(), "GRP_MSG_1", "Meet at 5?", senderJID, groupJID, nil)
	if ctxInfo == nil {
		t.Fatalf("expected non-nil ContextInfo")
	}
	if ctxInfo.GetStanzaID() != "GRP_MSG_1" {
		t.Errorf("expected StanzaID GRP_MSG_1, got %q", ctxInfo.GetStanzaID())
	}
	if ctxInfo.GetParticipant() != dmJID.String() {
		t.Errorf("expected non-AD Participant %q, got %q", dmJID.String(), ctxInfo.GetParticipant())
	}
	if ctxInfo.GetRemoteJID() != groupJID {
		t.Errorf("expected RemoteJID %q, got %q", groupJID, ctxInfo.GetRemoteJID())
	}
	if ctxInfo.QuotedMessage == nil || ctxInfo.QuotedMessage.GetConversation() != "Meet at 5?" {
		t.Errorf("expected QuotedMessage preserved, got %+v", ctxInfo.QuotedMessage)
	}

	// 2. Incoming private reply extracts RemoteJID as QuotedChatID + resolves group name
	ts := time.Unix(1700000100, 0)
	evtMsg, ok := adapter.extractDomainMessage(&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: dmJID, Sender: dmJID},
			ID:            "PRIV_IN_1",
			Timestamp:     ts,
		},
		Message: &waE2E.Message{
			ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text:        proto.String("Sounds good"),
				ContextInfo: ctxInfo,
			},
		},
	})
	if !ok {
		t.Fatalf("expected incoming private reply to extract cleanly")
	}
	if evtMsg.QuotedChatID != groupJID || evtMsg.QuotedChatName != "Design Team" {
		t.Fatalf("expected QuotedChatID=%q QuotedChatName=%q, got %q / %q", groupJID, "Design Team", evtMsg.QuotedChatID, evtMsg.QuotedChatName)
	}

	// 3. History & unread SQLite round-trip preserves QuotedChatID and QuotedChatName
	adapter.saveHistoryMessage(evtMsg)
	adapter.saveUnreadMessage(evtMsg)

	hist, err := adapter.GetChatHistory(context.Background(), dmJID.String(), 5, time.Time{})
	if err != nil || len(hist) != 1 {
		t.Fatalf("expected 1 history msg, got len=%d err=%v", len(hist), err)
	}
	if hist[0].QuotedChatID != groupJID || hist[0].QuotedChatName != "Design Team" {
		t.Errorf("history round-trip lost quoted group info: %+v", hist[0])
	}

	unreads, err := adapter.GetUnreadMessages(context.Background())
	if err != nil || len(unreads) != 1 {
		t.Fatalf("expected 1 unread msg, got len=%d err=%v", len(unreads), err)
	}
	if unreads[0].QuotedChatID != groupJID || unreads[0].QuotedChatName != "Design Team" {
		t.Errorf("unread round-trip lost quoted group info: %+v", unreads[0])
	}

	// 4. LID-addressed group converts PN Sender -> @lid Participant and clones cached QuotedMessage
	lidGroupJID := types.NewJID("120363000999888777", types.GroupServer)
	bobLID := types.NewJID("202808741634244", types.HiddenUserServer)
	bobPN := types.NewJID("919876543210", types.DefaultUserServer)
	origGrpMsg := &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text:        proto.String("Are we shipping today?"),
			ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("EARLIER_ID")},
		},
	}
	extracted, ok := adapter.extractDomainMessage(&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:           lidGroupJID,
				Sender:         bobLID,
				SenderAlt:      bobPN,
				IsGroup:        true,
				AddressingMode: types.AddressingModeLID,
			},
			ID:        "LID_GRP_MSG_1",
			Timestamp: ts,
			PushName:  "Bob",
		},
		Message: origGrpMsg,
	})
	if !ok {
		t.Fatalf("expected LID group message extracted cleanly")
	}
	adapter.saveHistoryMessage(extracted, origGrpMsg)

	privCtx := adapter.buildOutgoingContextInfo(context.Background(), bobPN.String(), extracted.ID, extracted.Body, extracted.Sender, lidGroupJID.String(), nil)
	if privCtx == nil {
		t.Fatalf("expected non-nil ContextInfo for LID private reply")
	}
	if privCtx.GetParticipant() != bobLID.String() {
		t.Errorf("expected LID Participant %q for LID-addressed group, got %q", bobLID.String(), privCtx.GetParticipant())
	}
	if privCtx.GetRemoteJID() != lidGroupJID.String() {
		t.Errorf("expected RemoteJID %q, got %q", lidGroupJID.String(), privCtx.GetRemoteJID())
	}
	if privCtx.QuotedMessage == nil || privCtx.QuotedMessage.ExtendedTextMessage == nil || privCtx.QuotedMessage.ExtendedTextMessage.GetText() != "Are we shipping today?" {
		t.Errorf("expected cloned raw QuotedMessage preserved, got %+v", privCtx.QuotedMessage)
	}
	if privCtx.QuotedMessage.ExtendedTextMessage.ContextInfo != nil {
		t.Errorf("expected nested ContextInfo stripped from cloned QuotedMessage")
	}

	// 5. saveLocalGroups on a file-backed SQLite pool with busy_timeout must not self-deadlock
	dbPath := filepath.Join(t.TempDir(), "groups.db")
	fileDB, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatalf("failed to open file sqlite: %v", err)
	}
	defer func() { _ = fileDB.Close() }()
	fileDB.SetMaxOpenConns(10)
	_, _ = fileDB.Exec(`PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL;
		CREATE TABLE watui_groups (jid TEXT PRIMARY KEY, name TEXT, addressing_mode TEXT);`)

	poolAdapter := &Adapter{localDB: fileDB}
	done := make(chan struct{})
	go func() {
		poolAdapter.saveLocalGroups([]*types.GroupInfo{
			{
				JID:            lidGroupJID,
				GroupName:      types.GroupName{Name: "Design Team"},
				AddressingMode: types.AddressingModeLID,
				Participants: []types.GroupParticipant{
					{JID: bobLID, LID: bobLID, PhoneNumber: bobPN},
				},
			},
		})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("saveLocalGroups deadlocked on pooled SQLite connection")
	}
	if mode := poolAdapter.getGroupAddressingMode(context.Background(), lidGroupJID.String()); mode != types.AddressingModeLID {
		t.Errorf("expected saved addressing_mode %q, got %q", types.AddressingModeLID, mode)
	}
}
