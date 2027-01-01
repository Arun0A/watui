package daemon

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"watui/internal/domain"
)

type mockAdapter struct {
	msgHandler      domain.MessageHandler
	statusHandler   domain.StatusHandler
	contactsHandler func([]domain.Contact)
	dismissHandler  func(string)
	archivedHandler func(string, bool)
	lastTextQuoted  []string
	lastFileQuoted  []string
}

func (m *mockAdapter) Connect(ctx context.Context) error { return nil }
func (m *mockAdapter) Disconnect()                       {}
func (m *mockAdapter) Logout(ctx context.Context) error  { return nil }
func (m *mockAdapter) ResetConnection()                  {}
func (m *mockAdapter) IsLoggedIn() bool                  { return true }
func (m *mockAdapter) OnMessage(h domain.MessageHandler) { m.msgHandler = h }
func (m *mockAdapter) OnStatus(h domain.StatusHandler)   { m.statusHandler = h }
func (m *mockAdapter) OnContactsUpdated(h func([]domain.Contact)) {
	m.contactsHandler = h
}
func (m *mockAdapter) OnChatDismissed(h func(string)) { m.dismissHandler = h }
func (m *mockAdapter) SendTextMessage(ctx context.Context, chatID string, text string, quotedMsg ...string) (domain.Message, error) {
	m.lastTextQuoted = append([]string(nil), quotedMsg...)
	var qRemote string
	if len(quotedMsg) > 3 {
		qRemote = quotedMsg[3]
	}
	return domain.Message{ID: "TEST1", ChatID: chatID, Body: text, QuotedChatID: qRemote}, nil
}
func (m *mockAdapter) SendFileMessage(ctx context.Context, chatID string, filePath string, caption string, quotedMsg ...string) (domain.Message, error) {
	m.lastFileQuoted = append([]string(nil), quotedMsg...)
	var qID, qRemote string
	if len(quotedMsg) > 0 {
		qID = quotedMsg[0]
	}
	if len(quotedMsg) > 3 {
		qRemote = quotedMsg[3]
	}
	return domain.Message{ID: "FILE1", ChatID: chatID, Body: caption, QuotedID: qID, QuotedChatID: qRemote}, nil
}
func (m *mockAdapter) GetContacts(ctx context.Context) ([]domain.Contact, error) {
	return []domain.Contact{{JID: "friend@s.whatsapp.net", Name: "My Friend"}}, nil
}
func (m *mockAdapter) MarkRead(ctx context.Context, chatID string, senderID string, messageIDs []string) error {
	return nil
}
func (m *mockAdapter) GetUnreadMessages(ctx context.Context) ([]domain.Message, error) {
	return []domain.Message{{ID: "U1", ChatID: "friend@s.whatsapp.net", Body: "Hello"}}, nil
}
func (m *mockAdapter) DismissUnread(ctx context.Context, chatID string) error {
	return nil
}
func (m *mockAdapter) Sync(ctx context.Context) error { return nil }
func (m *mockAdapter) DownloadMedia(ctx context.Context, msg domain.Message) (string, error) {
	return "/tmp/downloaded.jpg", nil
}
func (m *mockAdapter) EnsureGroupNames(ctx context.Context, jids []string) {}
func (m *mockAdapter) IsChatArchived(chatID string) bool                   { return chatID == "archived@g.us" }
func (m *mockAdapter) GetArchivedChats() map[string]bool {
	return map[string]bool{"archived@g.us": true}
}
func (m *mockAdapter) SetChatArchived(ctx context.Context, chatID string, archived bool) error {
	return nil
}
func (m *mockAdapter) OnChatArchived(h func(string, bool)) { m.archivedHandler = h }
func (m *mockAdapter) IsChatMuted(chatID string) bool      { return chatID == "muted@g.us" }
func (m *mockAdapter) GetMutedChats() map[string]bool {
	return map[string]bool{"muted@g.us": true}
}
func (m *mockAdapter) SetChatMuted(ctx context.Context, chatID string, muted bool, duration time.Duration) error {
	return nil
}
func (m *mockAdapter) DeleteMessage(ctx context.Context, chatID string, messageID string, deleteForEveryone bool, sender ...string) error {
	return nil
}
func (m *mockAdapter) EditMessage(ctx context.Context, chatID string, messageID string, newText string) error {
	return nil
}
func (m *mockAdapter) ReactMessage(ctx context.Context, chatID string, messageID string, emoji string, sender ...string) error {
	return nil
}
func (m *mockAdapter) GetChatHistory(ctx context.Context, chatID string, limit int, beforeTimestamp time.Time) ([]domain.Message, error) {
	return []domain.Message{{ID: "HIST1", ChatID: chatID, Body: "History message"}}, nil
}
func (m *mockAdapter) GetGroupParticipants(ctx context.Context, groupJID string) ([]domain.Contact, error) {
	return []domain.Contact{{JID: "user1@s.whatsapp.net", Name: "User One"}}, nil
}
func (m *mockAdapter) GetChatEphemeralTimer(chatID string) uint32 {
	if chatID == "ephemeral@s.whatsapp.net" {
		return 86400
	}
	return 0
}
func (m *mockAdapter) GetEphemeralChats() map[string]uint32 {
	return map[string]uint32{"ephemeral@s.whatsapp.net": 86400}
}
func (m *mockAdapter) OnChatEphemeral(h func(string, uint32)) {}
func (m *mockAdapter) SetChatDisappearingTimer(ctx context.Context, chatID string, timer time.Duration) error {
	return nil
}
func (m *mockAdapter) GetMessageReceipts(ctx context.Context, chatID string, messageID string) (*domain.MessageReceiptDetails, error) {
	return &domain.MessageReceiptDetails{
		MessageID: messageID,
		ChatID:    chatID,
		Status:    domain.MessageStatusRead,
		SentAt:    time.Now().Add(-5 * time.Minute),
		ReadAt:    time.Now(),
	}, nil
}
func (m *mockAdapter) SubscribePresence(ctx context.Context, jid string) error { return nil }
func (m *mockAdapter) GetUserPresence(jid string) (domain.UserPresence, bool) {
	return domain.UserPresence{JID: jid, IsOnline: true}, true
}
func (m *mockAdapter) OnPresence(h domain.PresenceHandler)    {}
func (m *mockAdapter) OnReceipt(h domain.ReceiptHandler)      {}
func (m *mockAdapter) ReloadConfig(ctx context.Context) error { return nil }

func TestIPCEndToEnd(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "watui.db")

	mock := &mockAdapter{}
	server, err := NewServer(mock, dbPath)
	if err != nil {
		t.Fatalf("Failed to create daemon server: %v", err)
	}
	defer server.Close()

	if server.HasActiveClients() {
		t.Errorf("Expected 0 active clients initially")
	}

	// Connect client
	client, err := ConnectRemote(dbPath)
	if err != nil {
		t.Fatalf("Failed to connect client: %v", err)
	}
	defer client.Disconnect()

	// Wait briefly for connection registration
	time.Sleep(50 * time.Millisecond)
	if !server.HasActiveClients() {
		t.Errorf("Expected active client")
	}

	// Verify immediate connection status dispatch
	var receivedStatus domain.ConnectionStatus
	client.OnStatus(func(s domain.ConnectionStatus) {
		receivedStatus = s
	})
	if receivedStatus != domain.StatusConnected {
		t.Errorf("Expected initial status %q, got %q", domain.StatusConnected, receivedStatus)
	}

	// Verify contacts
	contacts, err := client.GetContacts(context.Background())
	if err != nil || len(contacts) != 1 || contacts[0].Name != "My Friend" {
		t.Errorf("Unexpected contacts: %v, err: %v", contacts, err)
	}

	// Verify unread messages
	unreads, err := client.GetUnreadMessages(context.Background())
	if err != nil || len(unreads) != 1 || unreads[0].Body != "Hello" {
		t.Errorf("Unexpected unreads: %v, err: %v", unreads, err)
	}

	// Verify sending message over RPC (including optional QuotedRemoteJID)
	sent, err := client.SendTextMessage(context.Background(), "friend@s.whatsapp.net", "Hi there!", "Q1", "Orig", "friend@s.whatsapp.net", "120363000111222333@g.us")
	if err != nil || sent.Body != "Hi there!" || sent.QuotedChatID != "120363000111222333@g.us" {
		t.Errorf("Unexpected sent message: %+v, err: %v", sent, err)
	}
	if len(mock.lastTextQuoted) != 4 || mock.lastTextQuoted[3] != "120363000111222333@g.us" {
		t.Errorf("Expected QuotedRemoteJID forwarded in SendTextMessage, got %v", mock.lastTextQuoted)
	}

	sentFile, err := client.SendFileMessage(context.Background(), "friend@s.whatsapp.net", "/tmp/pic.jpg", "Look", "Q2", "Orig2", "friend@s.whatsapp.net", "120363000111222333@g.us")
	if err != nil || sentFile.QuotedID != "Q2" || sentFile.QuotedChatID != "120363000111222333@g.us" {
		t.Errorf("Unexpected sent file message: %+v, err: %v", sentFile, err)
	}
	if len(mock.lastFileQuoted) != 4 || mock.lastFileQuoted[3] != "120363000111222333@g.us" {
		t.Errorf("Expected QuotedRemoteJID forwarded in SendFileMessage, got %v", mock.lastFileQuoted)
	}

	// Verify archived check
	if !client.IsChatArchived("archived@g.us") {
		t.Errorf("Expected archived true for archived@g.us")
	}
	if client.IsChatArchived("friend@s.whatsapp.net") {
		t.Errorf("Expected archived false for friend")
	}

	// Verify SetChatArchived RPC
	if err := client.SetChatArchived(context.Background(), "friend@s.whatsapp.net", true); err != nil {
		t.Errorf("SetChatArchived failed: %v", err)
	}
	if !client.IsChatArchived("friend@s.whatsapp.net") {
		t.Errorf("Expected friend to be archived after SetChatArchived")
	}

	// Verify GetChatHistory RPC
	hist, err := client.GetChatHistory(context.Background(), "friend@s.whatsapp.net", 5, time.Time{})
	if err != nil || len(hist) != 1 || hist[0].ID != "HIST1" {
		t.Errorf("Unexpected GetChatHistory: %v, err: %v", hist, err)
	}

	// Verify live event broadcast
	var receivedMsg domain.Message
	msgReceived := make(chan struct{})
	client.OnMessage(func(msg domain.Message) {
		receivedMsg = msg
		close(msgReceived)
	})

	mock.msgHandler(domain.Message{
		ID:     "LIVE1",
		ChatID: "friend@s.whatsapp.net",
		Body:   "Live incoming message",
	})

	select {
	case <-msgReceived:
		if receivedMsg.Body != "Live incoming message" {
			t.Errorf("Unexpected message body: %s", receivedMsg.Body)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Timed out waiting for live message event")
	}

	// Disconnect client
	client.Disconnect()
	time.Sleep(50 * time.Millisecond)

	if server.HasActiveClients() {
		t.Errorf("Expected 0 active clients after disconnect")
	}
}

func TestConcurrentIPCExecution(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "watui.db")

	mock := &mockAdapter{}
	server, err := NewServer(mock, dbPath)
	if err != nil {
		t.Fatalf("Failed to create daemon server: %v", err)
	}
	defer server.Close()

	client, err := ConnectRemote(dbPath)
	if err != nil {
		t.Fatalf("Failed to connect client: %v", err)
	}
	defer client.Disconnect()

	// Concurrent calls
	const count = 10
	errChan := make(chan error, count)
	for i := 0; i < count; i++ {
		go func(idx int) {
			if idx%2 == 0 {
				_, err := client.GetUnreadMessages(context.Background())
				errChan <- err
			} else {
				_, err := client.GetChatHistory(context.Background(), "friend@s.whatsapp.net", 5, time.Time{})
				errChan <- err
			}
		}(i)
	}

	for i := 0; i < count; i++ {
		select {
		case err := <-errChan:
			if err != nil {
				t.Fatalf("Concurrent call failed: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("Timeout waiting for concurrent calls")
		}
	}
}

func TestIPCReloadConfig(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "watui.db")

	mock := &mockAdapter{}
	server, err := NewServer(mock, dbPath)
	if err != nil {
		t.Fatalf("Failed to create server: %v", err)
	}
	defer server.Close()

	reloaded := false
	server.SetOnReloadConfig(func() error {
		reloaded = true
		return nil
	})

	client, err := ConnectRemote(dbPath)
	if err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	defer client.Disconnect()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := client.ReloadConfig(ctx); err != nil {
		t.Fatalf("ReloadConfig failed: %v", err)
	}

	if !reloaded {
		t.Errorf("Expected reloaded to be true, got false")
	}
}

func TestIPCOnChatArchived(t *testing.T) {
	tmpDir := t.TempDir()
	dbPath := filepath.Join(tmpDir, "watui.db")

	mock := &mockAdapter{}
	server, err := NewServer(mock, dbPath)
	if err != nil {
		t.Fatalf("Failed to create server: %v", err)
	}
	defer server.Close()

	client, err := ConnectRemote(dbPath)
	if err != nil {
		t.Fatalf("Failed to connect: %v", err)
	}
	defer client.Disconnect()

	type archEvt struct {
		chatID   string
		archived bool
	}
	archivedCh := make(chan archEvt, 2)

	client.OnChatArchived(func(chatID string, archived bool) {
		archivedCh <- archEvt{chatID, archived}
	})

	// Simulate WhatsApp archiving chat remotely (e.g. from official client)
	if mock.archivedHandler != nil {
		mock.archivedHandler("remotegroup@g.us", true)
	} else {
		t.Fatal("mock.archivedHandler was not registered by daemon server")
	}

	select {
	case evt := <-archivedCh:
		if evt.chatID != "remotegroup@g.us" || !evt.archived {
			t.Errorf("Unexpected archive event: %+v", evt)
		}
		if !client.IsChatArchived("remotegroup@g.us") {
			t.Errorf("Expected client.IsChatArchived to be true")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Timeout waiting for remote archive event")
	}

	// Simulate unarchiving remotely
	mock.archivedHandler("remotegroup@g.us", false)

	select {
	case evt := <-archivedCh:
		if evt.chatID != "remotegroup@g.us" || evt.archived {
			t.Errorf("Unexpected unarchive event: %+v", evt)
		}
		if client.IsChatArchived("remotegroup@g.us") {
			t.Errorf("Expected client.IsChatArchived to be false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Timeout waiting for remote unarchive event")
	}
}
