package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"watui/internal/config"
	"watui/internal/domain"
	"watui/internal/media"
)

type mockAdapter struct {
	mu                    sync.RWMutex
	msgHandler            domain.MessageHandler
	statusHandler         domain.StatusHandler
	archivedChats         map[string]bool
	archivedHandler       func(string, bool)
	mutedChats            map[string]bool
	lastMuteDuration      time.Duration
	lastSentText          string
	lastSentChatID        string
	lastQuotedID          string
	lastQuotedSender      string
	lastQuotedRemoteJID   string
	lastDeletedID         string
	lastDeleteForEveryone bool
	deleteErr             error
	lastEditedID          string
	lastEditedText        string
	editErr               error
	lastReactedID         string
	lastReactedEmoji      string
	reactErr              error
	dismissedChats        []string
	historyMessages       map[string][]domain.Message
	participants          []domain.Contact
	ephemeralChats        map[string]uint32
	ephemeralHandler      func(string, uint32)
	receipts              map[string]*domain.MessageReceiptDetails
	presences             map[string]domain.UserPresence
	presenceHandler       domain.PresenceHandler
	receiptHandler        domain.ReceiptHandler
	reloadConfigCalls     int32
	markedReadIDs         []string
	markReadCh            chan []string
}

func (m *mockAdapter) Connect(ctx context.Context) error { return nil }
func (m *mockAdapter) Disconnect()                       {}
func (m *mockAdapter) Logout(ctx context.Context) error  { return nil }
func (m *mockAdapter) ResetConnection()                  {}
func (m *mockAdapter) IsLoggedIn() bool                  { return true }
func (m *mockAdapter) OnMessage(h domain.MessageHandler) { m.msgHandler = h }
func (m *mockAdapter) OnStatus(h domain.StatusHandler)   { m.statusHandler = h }
func (m *mockAdapter) SendTextMessage(ctx context.Context, c, t string, q ...string) (domain.Message, error) {
	m.lastSentChatID = c
	m.lastSentText = t
	m.lastQuotedID = ""
	m.lastQuotedSender = ""
	m.lastQuotedRemoteJID = ""
	if len(q) > 0 {
		m.lastQuotedID = q[0]
	}
	if len(q) > 2 {
		m.lastQuotedSender = q[2]
	}
	if len(q) > 3 {
		m.lastQuotedRemoteJID = q[3]
	}
	var qBody string
	if len(q) > 1 {
		qBody = q[1]
	}
	return domain.Message{
		ID:           "SENT1",
		ChatID:       c,
		IsFromMe:     true,
		Type:         domain.MessageTypeText,
		Body:         t,
		QuotedID:     m.lastQuotedID,
		QuotedText:   qBody,
		QuotedSender: m.lastQuotedSender,
		QuotedChatID: m.lastQuotedRemoteJID,
	}, nil
}
func (m *mockAdapter) GetContacts(ctx context.Context) ([]domain.Contact, error) {
	return []domain.Contact{
		{JID: "111@s.whatsapp.net", Name: "Alice Smith"},
		{JID: "222@s.whatsapp.net", Name: "Bob Jones"},
		{JID: "333@s.whatsapp.net", Name: "Charlie Brown"},
	}, nil
}
func (m *mockAdapter) MarkRead(ctx context.Context, c, s string, ids []string) error {
	m.mu.Lock()
	m.markedReadIDs = append(m.markedReadIDs, ids...)
	ch := m.markReadCh
	m.mu.Unlock()
	if ch != nil {
		ch <- append([]string(nil), ids...)
	}
	return nil
}
func (m *mockAdapter) OnContactsUpdated(h func([]domain.Contact)) {}
func (m *mockAdapter) GetUnreadMessages(ctx context.Context) ([]domain.Message, error) {
	return nil, nil
}
func (m *mockAdapter) DismissUnread(ctx context.Context, chatID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dismissedChats = append(m.dismissedChats, chatID)
	return nil
}
func (m *mockAdapter) Sync(ctx context.Context) error                      { return nil }
func (m *mockAdapter) OnChatDismissed(h func(chatID string))               {}
func (m *mockAdapter) EnsureGroupNames(ctx context.Context, jids []string) {}
func (m *mockAdapter) IsChatArchived(chatID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.archivedChats != nil {
		return m.archivedChats[chatID]
	}
	return false
}
func (m *mockAdapter) GetArchivedChats() map[string]bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make(map[string]bool)
	for k, v := range m.archivedChats {
		res[k] = v
	}
	return res
}
func (m *mockAdapter) SetChatArchived(ctx context.Context, chatID string, archived bool) error {
	m.mu.Lock()
	if m.archivedChats == nil {
		m.archivedChats = make(map[string]bool)
	}
	if archived {
		m.archivedChats[chatID] = true
	} else {
		delete(m.archivedChats, chatID)
	}
	handler := m.archivedHandler
	m.mu.Unlock()
	if handler != nil {
		handler(chatID, archived)
	}
	return nil
}
func (m *mockAdapter) OnChatArchived(h func(chatID string, archived bool)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.archivedHandler = h
}
func (m *mockAdapter) IsChatMuted(chatID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.mutedChats != nil {
		return m.mutedChats[chatID]
	}
	return false
}
func (m *mockAdapter) GetMutedChats() map[string]bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make(map[string]bool)
	for k, v := range m.mutedChats {
		res[k] = v
	}
	return res
}
func (m *mockAdapter) getLastMuteDuration() time.Duration {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lastMuteDuration
}
func (m *mockAdapter) SetChatMuted(ctx context.Context, chatID string, muted bool, duration time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mutedChats == nil {
		m.mutedChats = make(map[string]bool)
	}
	m.lastMuteDuration = duration
	if muted {
		m.mutedChats[chatID] = true
	} else {
		delete(m.mutedChats, chatID)
	}
	return nil
}
func (m *mockAdapter) GetChatEphemeralTimer(chatID string) uint32 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.ephemeralChats != nil {
		return m.ephemeralChats[chatID]
	}
	return 0
}
func (m *mockAdapter) GetEphemeralChats() map[string]uint32 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	res := make(map[string]uint32)
	for k, v := range m.ephemeralChats {
		res[k] = v
	}
	return res
}
func (m *mockAdapter) OnChatEphemeral(h func(chatID string, timer uint32)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ephemeralHandler = h
}
func (m *mockAdapter) SetChatDisappearingTimer(ctx context.Context, chatID string, timer time.Duration) error {
	m.mu.Lock()
	if m.ephemeralChats == nil {
		m.ephemeralChats = make(map[string]uint32)
	}
	timerSec := uint32(timer.Seconds())
	if timerSec > 0 {
		m.ephemeralChats[chatID] = timerSec
	} else {
		delete(m.ephemeralChats, chatID)
	}
	handler := m.ephemeralHandler
	m.mu.Unlock()
	if handler != nil {
		handler(chatID, timerSec)
	}
	return nil
}
func (m *mockAdapter) DownloadMedia(ctx context.Context, msg domain.Message) (string, error) {
	return "/tmp/mock_media.jpg", nil
}
func (m *mockAdapter) SendFileMessage(ctx context.Context, c, filePath, caption string, quotedMsg ...string) (domain.Message, error) {
	var quotedID, quotedBody, quotedSender string
	if len(quotedMsg) > 0 {
		quotedID = quotedMsg[0]
	}
	if len(quotedMsg) > 1 {
		quotedBody = quotedMsg[1]
	}
	if len(quotedMsg) > 2 {
		quotedSender = quotedMsg[2]
	}
	m.lastQuotedID = quotedID
	return domain.Message{
		ID:           "FILESENT1",
		ChatID:       c,
		IsFromMe:     true,
		Type:         domain.MessageTypeDocument,
		Body:         fmt.Sprintf("[Document: %s] %s", filepath.Base(filePath), caption),
		QuotedID:     quotedID,
		QuotedText:   quotedBody,
		QuotedSender: quotedSender,
	}, nil
}
func (m *mockAdapter) GetChatHistory(ctx context.Context, chatID string, limit int, beforeTimestamp time.Time) ([]domain.Message, error) {
	if m.historyMessages == nil {
		return nil, nil
	}
	all := m.historyMessages[chatID]
	var filtered []domain.Message
	for _, msg := range all {
		if beforeTimestamp.IsZero() || msg.Timestamp.Before(beforeTimestamp) {
			filtered = append(filtered, msg)
		}
	}
	if len(filtered) > limit {
		filtered = filtered[len(filtered)-limit:]
	}
	return filtered, nil
}

func (m *mockAdapter) GetGroupParticipants(ctx context.Context, groupJID string) ([]domain.Contact, error) {
	if m.participants != nil {
		return m.participants, nil
	}
	return nil, nil
}

func (m *mockAdapter) DeleteMessage(ctx context.Context, chatID string, messageID string, deleteForEveryone bool, sender ...string) error {
	m.lastDeletedID = messageID
	m.lastDeleteForEveryone = deleteForEveryone
	if m.deleteErr != nil {
		return m.deleteErr
	}
	return nil
}

func (m *mockAdapter) EditMessage(ctx context.Context, chatID string, messageID string, newText string) error {
	m.lastEditedID = messageID
	m.lastEditedText = newText
	if m.editErr != nil {
		return m.editErr
	}
	return nil
}

func (m *mockAdapter) ReactMessage(ctx context.Context, chatID string, messageID string, emoji string, sender ...string) error {
	m.lastReactedID = messageID
	m.lastReactedEmoji = emoji
	if m.reactErr != nil {
		return m.reactErr
	}
	return nil
}

func (m *mockAdapter) GetMessageReceipts(ctx context.Context, chatID string, messageID string) (*domain.MessageReceiptDetails, error) {
	if m.receipts != nil {
		if r, ok := m.receipts[messageID]; ok {
			return r, nil
		}
	}
	return &domain.MessageReceiptDetails{MessageID: messageID}, nil
}

func (m *mockAdapter) SubscribePresence(ctx context.Context, jid string) error {
	return nil
}

func (m *mockAdapter) GetUserPresence(jid string) (domain.UserPresence, bool) {
	if m.presences != nil {
		p, ok := m.presences[jid]
		return p, ok
	}
	return domain.UserPresence{}, false
}

func (m *mockAdapter) OnPresence(h domain.PresenceHandler) {
	m.presenceHandler = h
}

func (m *mockAdapter) OnReceipt(h domain.ReceiptHandler) {
	m.receiptHandler = h
}

func (m *mockAdapter) ReloadConfig(ctx context.Context) error {
	atomic.AddInt32(&m.reloadConfigCalls, 1)
	return nil
}

func TestUnreadModelLifecycle(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// 1. Initial state: Inbox zero
	if len(model.chatOrder) != 0 {
		t.Fatalf("Expected 0 unread chats initially, got %d", len(model.chatOrder))
	}

	// 2. Incoming message arrives -> added to unread queue
	msg1 := domain.Message{
		ID:         "MSG001",
		ChatID:     "123@s.whatsapp.net",
		Sender:     "123@s.whatsapp.net",
		SenderName: "Alice",
		Timestamp:  time.Now(),
		Body:       "Hey there!",
	}
	model.handleIncomingMessage(msg1)

	if len(model.chatOrder) != 1 {
		t.Fatalf("Expected 1 unread chat after message, got %d", len(model.chatOrder))
	}
	if model.unreadChats["123@s.whatsapp.net"].Messages[0].Body != "Hey there!" {
		t.Errorf("Unexpected body in unread chat")
	}

	// 3. Second message to same chat -> updates unread count
	msg2 := domain.Message{
		ID:         "MSG002",
		ChatID:     "123@s.whatsapp.net",
		Sender:     "123@s.whatsapp.net",
		SenderName: "Alice",
		Timestamp:  time.Now(),
		Body:       "Are you online?",
	}
	model.handleIncomingMessage(msg2)

	if len(model.chatOrder) != 1 {
		t.Fatalf("Expected still 1 chat in unread list, got %d", len(model.chatOrder))
	}
	if len(model.unreadChats["123@s.whatsapp.net"].Messages) != 2 {
		t.Errorf("Expected 2 unread messages for chat, got %d", len(model.unreadChats["123@s.whatsapp.net"].Messages))
	}

	// 4. Dismiss unread chat -> returns to inbox zero
	model.dismissUnread("123@s.whatsapp.net")
	if len(model.chatOrder) != 0 {
		t.Errorf("Expected 0 unread chats after dismiss, got %d", len(model.chatOrder))
	}
}

func TestContactFiltering(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	model.contacts = []domain.Contact{
		{JID: "111@s.whatsapp.net", Name: "Alice Smith"},
		{JID: "222@s.whatsapp.net", Name: "Bob Jones"},
		{JID: "333@s.whatsapp.net", Name: "Charlie Brown"},
	}

	// Empty query returns all
	model.filterContacts("")
	if len(model.filteredList) != 3 {
		t.Errorf("Expected 3 contacts for empty query, got %d", len(model.filteredList))
	}

	// Query 'bob' returns 1
	model.filterContacts("bob")
	if len(model.filteredList) != 1 || model.filteredList[0].Name != "Bob Jones" {
		t.Errorf("Expected Bob Jones, got %v", model.filteredList)
	}

	// Query '111' returns Alice by JID/phone
	model.filterContacts("111")
	if len(model.filteredList) != 1 || model.filteredList[0].Name != "Alice Smith" {
		t.Errorf("Expected Alice Smith, got %v", model.filteredList)
	}
}

func TestRebuildUnreadChats(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// Add an unread chat
	model.handleIncomingMessage(domain.Message{
		ID:         "M1",
		ChatID:     "alice@s.whatsapp.net",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Timestamp:  time.Now(),
		Body:       "Hello",
	})
	if len(model.chatOrder) != 1 {
		t.Fatalf("Expected 1 unread chat, got %d", len(model.chatOrder))
	}

	// Now simulate refresh after marking read on WhatsApp Web: unread list is empty
	model.rebuildUnreadChats([]domain.Message{})
	if len(model.chatOrder) != 0 || len(model.unreadChats) != 0 {
		t.Errorf("Expected 0 unread chats after rebuild with empty messages, got %d", len(model.chatOrder))
	}
}

func TestCenteredResponsiveView(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// Window resize to 120x40
	m, _ := model.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	updated := m.(*Model)

	if updated.width != 120 || updated.height != 40 {
		t.Errorf("Expected 120x40 dimensions, got %dx%d", updated.width, updated.height)
	}

	viewStr := updated.View()
	if viewStr == "" {
		t.Fatalf("View output should not be empty")
	}

	// Should contain watui header
	if !strings.Contains(viewStr, "watui") {
		t.Errorf("Expected view to contain 'watui'")
	}

	// Transition to contact picker with 'n'
	cmd := updated.updateUnreadList(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if cmd == nil {
		t.Fatalf("Expected cmd on 'n' transition")
	}
	if updated.view != ViewContactPicker {
		t.Errorf("Expected view to be ViewContactPicker, got %v", updated.view)
	}

	// Transition back with 'esc'
	escCmd := updated.updateContactPicker(tea.KeyMsg{Type: tea.KeyEsc})
	if escCmd == nil {
		t.Fatalf("Expected cmd on 'esc' transition")
	}
	if updated.view != ViewUnreadList {
		t.Errorf("Expected view to be ViewUnreadList, got %v", updated.view)
	}
}

func TestContactFilteringGroupsAndNonExistent(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	model.contacts = []domain.Contact{
		{JID: "111@s.whatsapp.net", Name: "Alice Smith"},
		{JID: "120363116925086343@g.us", Name: "Weekend Hikers", IsGroup: true},
		{JID: "120363999999999999@g.us", Name: "Book Club", IsGroup: true},
	}

	// 1. Searching for a non-existent contact name: should be completely empty
	model.filterContacts("nonexistent")
	if len(model.filteredList) != 0 {
		t.Fatalf("Expected 0 contacts for 'nonexistent', got %d: %v", len(model.filteredList), model.filteredList)
	}

	// 2. Searching for "g.us" should NOT match groups by their JID
	model.filterContacts("g.us")
	if len(model.filteredList) != 0 {
		t.Fatalf("Expected 0 contacts matching 'g.us', got %d: %v", len(model.filteredList), model.filteredList)
	}

	// 3. Searching for numeric group JID prefix "120363" should NOT match groups by JID
	model.filterContacts("120363")
	for _, c := range model.filteredList {
		if c.IsGroup {
			t.Errorf("Group should not have been matched by JID digits: %v", c)
		}
	}

	// 4. Searching for group name "hikers" should match the group
	model.filterContacts("hikers")
	if len(model.filteredList) != 1 || model.filteredList[0].Name != "Weekend Hikers" {
		t.Errorf("Expected 'Weekend Hikers', got %v", model.filteredList)
	}
}

func TestContactPickerWindowingAndPadding(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 80
	model.height = 20

	// Add 20 contacts
	for i := 1; i <= 20; i++ {
		model.contacts = append(model.contacts, domain.Contact{
			JID:  strings.Repeat("1", 8) + "@s.whatsapp.net",
			Name: "Contact Number " + strings.Repeat("A", i),
		})
	}

	model.filterContacts("")
	maxItems := model.maxVisibleContacts()
	if maxItems <= 0 {
		t.Fatalf("Expected positive maxVisibleContacts, got %d", maxItems)
	}

	// Navigate down past maxItems
	for i := 0; i < maxItems+3; i++ {
		model.updateContactPicker(tea.KeyMsg{Type: tea.KeyDown})
	}

	if model.contactCursor != maxItems+3 {
		t.Errorf("Expected contactCursor %d, got %d", maxItems+3, model.contactCursor)
	}
	if model.contactOffset <= 0 {
		t.Errorf("Expected contactOffset to scroll forward, got %d", model.contactOffset)
	}

	// Render view and check output
	viewLines := model.renderContactPickerView()
	viewStr := strings.Join(viewLines, "\n")
	if !strings.Contains(viewStr, ">") {
		t.Errorf("Expected selection cursor '>' in view")
	}

	// Now filter for non-existent contact
	model.filterContacts("zyxwvu")
	emptyLines := model.renderContactPickerView()
	emptyStr := strings.Join(emptyLines, "\n")
	if !strings.Contains(emptyStr, "No contacts found matching") {
		t.Errorf("Expected 'No contacts found matching' in empty view")
	}
	if strings.Contains(emptyStr, "Weekend Hikers") || strings.Contains(emptyStr, "Contact Number") {
		t.Errorf("Empty view must not contain leftover contact names")
	}
}

func TestChatViewportAndScrolling(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 80
	model.height = 24
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"
	model.activeName = "Best Friend"

	// Add several messages, including a long message
	for i := 1; i <= 15; i++ {
		model.activeMsgs = append(model.activeMsgs, domain.Message{
			ID:         "msg-" + strings.Repeat("x", i),
			ChatID:     model.activeChatID,
			Sender:     model.activeChatID,
			SenderName: "Best Friend",
			Timestamp:  time.Now(),
			Body:       "Message line " + strings.Repeat("Long text that wraps multiple lines in the terminal chat viewport. ", 3),
		})
	}

	// Scroll up with pgup
	model.updateChat(tea.KeyMsg{Type: tea.KeyPgUp})
	if model.chatScrollOffset <= 0 {
		t.Errorf("Expected chatScrollOffset > 0 after pgup")
	}

	// Scroll down with pgdown
	model.updateChat(tea.KeyMsg{Type: tea.KeyPgDown})

	// Scroll up with ctrl+y
	offsetBefore := model.chatScrollOffset
	model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlY})
	if model.chatScrollOffset <= offsetBefore {
		t.Errorf("Expected chatScrollOffset to increase after ctrl+y, got %d <= %d", model.chatScrollOffset, offsetBefore)
	}

	// Scroll down with ctrl+e
	offsetBefore = model.chatScrollOffset
	model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlE})
	if model.chatScrollOffset >= offsetBefore {
		t.Errorf("Expected chatScrollOffset to decrease after ctrl+e, got %d >= %d", model.chatScrollOffset, offsetBefore)
	}

	// Render chat view and verify it doesn't panic or exceed height
	chatLines := model.renderChatView()
	if len(chatLines) > model.height {
		t.Errorf("Chat view lines (%d) exceeded model height (%d)", len(chatLines), model.height)
	}

	// Verify that the line directly preceding the message input box is empty padding
	inputIdx := len(chatLines) - 2
	if chatLines[inputIdx-1] != "" {
		t.Errorf("Expected blank padding line directly above message input box, got: %q", chatLines[inputIdx-1])
	}
}

func TestIncomingMessageChatViewport(t *testing.T) {
	altJ := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}, Alt: true}
	altK := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}, Alt: true}
	for _, tt := range []struct {
		name           string
		keys           []tea.KeyMsg
		hidden         bool
		follow         bool
		exitNavigation bool
	}{
		{name: "follow at bottom", follow: true},
		{name: "follow while scrolled up", keys: []tea.KeyMsg{{Type: tea.KeyPgUp}}, follow: true},
		{name: "follow after leaving navigation", keys: []tea.KeyMsg{altJ}, follow: true, exitNavigation: true},
		{name: "navigating older messages", keys: []tea.KeyMsg{altJ}},
		{name: "navigating at bottom in hidden chat", keys: []tea.KeyMsg{altK}, hidden: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			model := NewModel(context.Background(), &mockAdapter{})
			model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
			model.view = ViewChat
			model.activeChatID = "111@s.whatsapp.net"
			model.activeName = "Alice"
			if tt.hidden {
				model.cfg = &config.Config{Hidden: []string{model.activeChatID}}
			}

			timestamp := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.Local)
			for i := 0; i < 15; i++ {
				model.activeMsgs = append(model.activeMsgs, domain.Message{
					ID:        fmt.Sprintf("msg-%d", i),
					ChatID:    model.activeChatID,
					Sender:    model.activeChatID,
					Timestamp: timestamp,
					Body:      fmt.Sprintf("Original message %d", i),
				})
			}
			for _, key := range tt.keys {
				model.Update(key)
			}
			if tt.exitNavigation {
				if model.chatScrollOffset <= 0 {
					t.Fatal("Expected to be scrolled up before leaving navigation")
				}
				model.Update(tea.KeyMsg{Type: tea.KeyEsc})
				if model.chatScrollOffset != 0 || !strings.Contains(strings.Join(model.renderChatView(), "\n"), "Original message 14") {
					t.Fatal("Expected Escape to show the latest message immediately")
				}
			}
			before := model.renderChatView()
			selected := model.selectedMsgIdx

			// Exercise a burst with a date divider, a quoted reply and wrapped text.
			model.msgChan <- domain.Message{
				ID:        "newest",
				ChatID:    model.activeChatID,
				Sender:    model.activeChatID,
				Timestamp: timestamp.AddDate(0, 0, 1),
				Body:      "Newest message",
			}
			model.Update(incomingMsg{
				ID:        "wrapped",
				ChatID:    model.activeChatID,
				Sender:    model.activeChatID,
				Timestamp: timestamp.AddDate(0, 0, 1),
				QuotedID:  "msg-14",
				Body:      strings.Repeat("New text that wraps in the terminal. ", 5),
			})
			after := model.renderChatView()

			if got := len(model.activeMsgs); got != 17 {
				t.Fatalf("Expected both incoming messages to be appended, got %d total messages", got)
			}
			if model.selectedMsgIdx != selected {
				t.Errorf("Expected selected message index %d, got %d", selected, model.selectedMsgIdx)
			}
			if tt.follow {
				if model.chatScrollOffset != 0 || !strings.Contains(strings.Join(after, "\n"), "Newest message") {
					t.Errorf("Expected chat to follow the latest message, got scroll offset %d", model.chatScrollOffset)
				}
				if strings.Contains(after[len(after)-1], "new message") {
					t.Errorf("Expected no new message notice outside nav mode, got footer %q", after[len(after)-1])
				}
				return
			}
			// Compare the transcript rows. The footer can change to show the new offset.
			messageAreaEnd := model.maxCanvasHeight() - 3
			if !slices.Equal(before[3:messageAreaEnd], after[3:messageAreaEnd]) {
				t.Errorf("Incoming messages shifted the visible chat history\nbefore: %q\nafter:  %q", before[3:messageAreaEnd], after[3:messageAreaEnd])
			}
			if !strings.Contains(after[len(after)-1], "2 new messages") {
				t.Errorf("Expected footer to show '2 new messages', got %q", after[len(after)-1])
			}

			// Exiting nav mode removes the new message notice and jumps to bottom.
			model.Update(tea.KeyMsg{Type: tea.KeyEsc})
			exited := model.renderChatView()
			if model.navNewMsgCount != 0 || strings.Contains(exited[len(exited)-1], "new message") {
				t.Errorf("Expected new message notice to clear on nav mode exit, got count=%d footer=%q", model.navNewMsgCount, exited[len(exited)-1])
			}
		})
	}

	t.Run("singular then plural notice and clearing on scroll to bottom", func(t *testing.T) {
		model := NewModel(context.Background(), &mockAdapter{})
		model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		model.view = ViewChat
		model.activeChatID = "111@s.whatsapp.net"
		model.activeName = "Alice"

		timestamp := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.Local)
		for i := 0; i < 15; i++ {
			model.activeMsgs = append(model.activeMsgs, domain.Message{
				ID:        fmt.Sprintf("msg-%d", i),
				ChatID:    model.activeChatID,
				Sender:    model.activeChatID,
				Timestamp: timestamp,
				Body:      fmt.Sprintf("Original message %d", i),
			})
		}

		// Enter nav mode and scroll up via 'k'
		model.Update(altK)
		model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})

		model.Update(incomingMsg{
			ID:        "inc-1",
			ChatID:    model.activeChatID,
			Sender:    model.activeChatID,
			Timestamp: timestamp.Add(time.Minute),
			Body:      "Incoming 1",
		})
		view1 := model.renderChatView()
		if !strings.Contains(view1[len(view1)-1], "1 new message") {
			t.Errorf("Expected footer to show '1 new message', got %q", view1[len(view1)-1])
		}

		model.Update(incomingMsg{
			ID:        "inc-2",
			ChatID:    model.activeChatID,
			Sender:    model.activeChatID,
			Timestamp: timestamp.Add(2 * time.Minute),
			Body:      "Incoming 2",
		})
		view2 := model.renderChatView()
		if !strings.Contains(view2[len(view2)-1], "2 new messages") {
			t.Errorf("Expected footer to show '2 new messages', got %q", view2[len(view2)-1])
		}

		// Scrolling all the way down in nav mode clears the notice since latest messages are now visible
		for i := 0; i < 5; i++ {
			model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
		}
		viewBottom := model.renderChatView()
		if model.chatScrollOffset != 0 {
			t.Fatalf("Expected scroll offset 0 at newest message, got %d", model.chatScrollOffset)
		}
		if model.navNewMsgCount != 0 || strings.Contains(viewBottom[len(viewBottom)-1], "new message") {
			t.Errorf("Expected new message notice to clear after scrolling to bottom, got footer %q", viewBottom[len(viewBottom)-1])
		}
	})
}

func TestViewLineCountNeverExceedsHeight(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// Add 8 unread chats with newlines and long text like user screenshot
	for i := 1; i <= 8; i++ {
		model.handleIncomingMessage(domain.Message{
			ID:         fmt.Sprintf("msg-%d", i),
			ChatID:     fmt.Sprintf("chat-%d@s.whatsapp.net", i),
			Sender:     fmt.Sprintf("sender-%d", i),
			SenderName: fmt.Sprintf("Contact %d", i),
			Timestamp:  time.Now(),
			Body:       "Line 1 of message\nLine 2 of message https://example.com/very/long/url",
		})
	}

	for _, h := range []int{15, 20, 24, 30, 40} {
		model.width = 80
		model.height = h
		view := model.View()
		lines := strings.Split(view, "\n")
		t.Logf("Height %d: rendered %d lines", h, len(lines))
		if len(lines) > h {
			t.Errorf("For terminal height %d, View() produced %d lines (exceeded by %d lines!)",
				h, len(lines), len(lines)-h)
		}

		// Also check ViewEmojiPicker
		model.view = ViewEmojiPicker
		emojiView := model.View()
		emojiLines := strings.Split(emojiView, "\n")
		if len(emojiLines) > h {
			t.Errorf("For terminal height %d, ViewEmojiPicker produced %d lines (exceeded by %d lines!)",
				h, len(emojiLines), len(emojiLines)-h)
		}
		model.view = ViewUnreadList
	}
}

func TestHeaderDividerAlignment(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 120
	model.height = 30

	// Check unread view
	view := model.View()
	lines := strings.Split(view, "\n")
	var headerLine, dividerLine string
	for _, l := range lines {
		if strings.Contains(l, "watui") {
			headerLine = l
		}
		if strings.Contains(l, "───") {
			dividerLine = l
		}
	}

	if headerLine == "" || dividerLine == "" {
		t.Fatalf("Could not find header or divider in view")
	}

	// Verify both lines start with the same left padding
	headerLeadingSpaces := len(headerLine) - len(strings.TrimLeft(headerLine, " "))
	dividerLeadingSpaces := len(dividerLine) - len(strings.TrimLeft(dividerLine, " "))

	if dividerLeadingSpaces == 0 {
		t.Errorf("Divider line starts at column 0 without prefix! Expected %d spaces", headerLeadingSpaces)
	}
	if headerLeadingSpaces != dividerLeadingSpaces {
		t.Errorf("Header indent (%d) != divider indent (%d)", headerLeadingSpaces, dividerLeadingSpaces)
	}
}

func TestGroupChatLabelingAndSnippetContext(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 100
	model.height = 30

	// Set cached contacts including a group
	model.contacts = []domain.Contact{
		{
			JID:     "120363311130744191@g.us",
			Name:    "Hiking Club",
			IsGroup: true,
		},
	}

	// Message from Meghaj in the Hiking Club group
	groupMsg := domain.Message{
		ID:         "MSG_GRP_1",
		ChatID:     "120363311130744191@g.us",
		ChatName:   "Hiking Club",
		Sender:     "919876543210@s.whatsapp.net",
		SenderName: "Meghaj S",
		Timestamp:  time.Now(),
		Body:       "Who is coming this Saturday?",
	}
	model.handleIncomingMessage(groupMsg)

	// Check unread chat was created with group name, NOT sender name
	chat, exists := model.unreadChats["120363311130744191@g.us"]
	if !exists {
		t.Fatalf("Expected group chat in unreadChats")
	}
	if chat.Name != "Hiking Club" {
		t.Errorf("Expected chat.Name to be 'Hiking Club', got %q", chat.Name)
	}
	if !chat.IsGroup {
		t.Errorf("Expected chat.IsGroup to be true")
	}

	// Check view output
	viewLines := model.renderUnreadListView()
	joined := strings.Join(viewLines, "\n")

	// Title should include [Group] tag and group name
	if !strings.Contains(joined, "[Group] Hiking Club") {
		t.Errorf("View should display '[Group] Hiking Club', got:\n%s", joined)
	}

	// Snippet must include sender name prefix
	if !strings.Contains(joined, "Meghaj S: Who is coming this Saturday?") {
		t.Errorf("Snippet should include 'Meghaj S: Who is coming this Saturday?', got:\n%s", joined)
	}
}

func TestContactCacheUpdatesUnreadChatNames(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// Message arrives before contacts are loaded (ChatName unknown)
	model.handleIncomingMessage(domain.Message{
		ID:         "MSG_EARLY",
		ChatID:     "120363999999999999@g.us",
		ChatName:   "",
		Sender:     "123@s.whatsapp.net",
		SenderName: "Early Sender",
		Timestamp:  time.Now(),
		Body:       "hello group",
	})

	chat := model.unreadChats["120363999999999999@g.us"]
	if chat.Name == "Early Sender" {
		t.Errorf("Chat name should NOT be the sender's individual name 'Early Sender'")
	}

	// Now contacts load with the real group name
	model.contacts = []domain.Contact{
		{
			JID:     "120363999999999999@g.us",
			Name:    "Alpha Project",
			IsGroup: true,
		},
	}
	model.updateUnreadChatNames()

	if chat.Name != "Alpha Project" {
		t.Errorf("Expected chat.Name to update to 'Alpha Project', got %q", chat.Name)
	}
}

func TestHiddenChatsIgnored(t *testing.T) {
	adapter := &mockAdapter{}
	cfg := &config.Config{
		Hide: []string{
			"Spam Group",
			"9998887777",
			"120363000000000000@g.us",
		},
	}
	model := NewModel(context.Background(), adapter, cfg)

	// 1. Message to hidden group by name
	model.handleIncomingMessage(domain.Message{
		ID:         "M1",
		ChatID:     "120363111111111111@g.us",
		ChatName:   "Spam Group",
		Sender:     "123@s.whatsapp.net",
		SenderName: "Spammer",
		Timestamp:  time.Now(),
		Body:       "Buy crypto now!",
	})

	if len(model.chatOrder) != 0 {
		t.Errorf("Expected 0 unread chats for hidden group by name, got %d", len(model.chatOrder))
	}

	// 2. Message to hidden contact by phone
	model.handleIncomingMessage(domain.Message{
		ID:         "M2",
		ChatID:     "9998887777@s.whatsapp.net",
		ChatName:   "Unknown",
		Sender:     "9998887777@s.whatsapp.net",
		SenderName: "Caller",
		Timestamp:  time.Now(),
		Body:       "Limited offer",
	})

	if len(model.chatOrder) != 0 {
		t.Errorf("Expected 0 unread chats for hidden phone, got %d", len(model.chatOrder))
	}

	// 3. Message to hidden JID
	model.handleIncomingMessage(domain.Message{
		ID:         "M3",
		ChatID:     "120363000000000000@g.us",
		ChatName:   "Another Group",
		Sender:     "123@s.whatsapp.net",
		SenderName: "Member",
		Timestamp:  time.Now(),
		Body:       "Spam message",
	})

	if len(model.chatOrder) != 0 {
		t.Errorf("Expected 0 unread chats for hidden JID, got %d", len(model.chatOrder))
	}

	// 4. Message to legitimate unhidden contact
	model.handleIncomingMessage(domain.Message{
		ID:         "M4",
		ChatID:     "1112223333@s.whatsapp.net",
		ChatName:   "Alice Friend",
		Sender:     "1112223333@s.whatsapp.net",
		SenderName: "Alice",
		Timestamp:  time.Now(),
		Body:       "Are we meeting today?",
	})

	if len(model.chatOrder) != 1 {
		t.Fatalf("Expected 1 unread chat for regular message, got %d", len(model.chatOrder))
	}
}

func TestMutedChatsDisplayAndCount(t *testing.T) {
	adapter := &mockAdapter{}
	cfg := &config.Config{
		Mute: []string{
			"High Volume Group",
			"+1 555-0123",
		},
	}
	model := NewModel(context.Background(), adapter, cfg)
	model.width = 100
	model.height = 30

	// 1. Message to muted group
	model.handleIncomingMessage(domain.Message{
		ID:         "M1",
		ChatID:     "120363555555555555@g.us",
		ChatName:   "High Volume Group",
		Sender:     "123@s.whatsapp.net",
		SenderName: "Member",
		Timestamp:  time.Now(),
		Body:       "Lots of chatter here",
	})

	// Muted chat MUST appear in unread inbox
	if len(model.chatOrder) != 1 {
		t.Fatalf("Expected 1 unread chat for muted group, got %d", len(model.chatOrder))
	}

	chat := model.unreadChats["120363555555555555@g.us"]
	if chat == nil {
		t.Fatalf("Expected unread chat to exist in model")
	}
	if !chat.IsMuted {
		t.Errorf("Expected chat.IsMuted to be true")
	}
	if chat.UnreadCount != 1 {
		t.Errorf("Expected unread count 1, got %d", chat.UnreadCount)
	}

	// Rendered view must show [Muted] badge
	view := model.renderUnreadListView()
	joinedView := strings.Join(view, "\n")
	if !strings.Contains(joinedView, "[Muted] [Group] High Volume Group") {
		t.Errorf("Expected view to show '[Muted] [Group] High Volume Group', got:\n%s", joinedView)
	}

	// 2. Message to muted phone contact
	model.handleIncomingMessage(domain.Message{
		ID:         "M2",
		ChatID:     "15550123@s.whatsapp.net",
		ChatName:   "Bob Support",
		Sender:     "15550123@s.whatsapp.net",
		SenderName: "Bob",
		Timestamp:  time.Now(),
		Body:       "Automated alert",
	})

	if len(model.chatOrder) != 2 {
		t.Fatalf("Expected 2 unread chats, got %d", len(model.chatOrder))
	}

	chat2 := model.unreadChats["15550123@s.whatsapp.net"]
	if chat2 == nil || !chat2.IsMuted {
		t.Errorf("Expected second chat to be muted")
	}
}

func TestPinnedChatsLifecycle(t *testing.T) {
	adapter := &mockAdapter{}
	cfg := &config.Config{
		Pin: []string{
			"Work Team",
			"Alice Smith",
		},
	}
	model := NewModel(context.Background(), adapter, cfg)
	model.width = 100
	model.height = 30

	// 1. Initial state: Both pinned chats exist even with 0 unread
	if len(model.chatOrder) != 2 {
		t.Fatalf("Expected 2 pinned chats initially, got %d", len(model.chatOrder))
	}

	// View should display pinned chats with PIN badges
	view := model.renderUnreadListView()
	joinedView := strings.Join(view, "\n")
	if !strings.Contains(joinedView, "* Work Team") {
		t.Errorf("Expected view to show '* Work Team', got:\n%s", joinedView)
	}
	if !strings.Contains(joinedView, "* Alice Smith") {
		t.Errorf("Expected view to show '* Alice Smith', got:\n%s", joinedView)
	}
	if !strings.Contains(joinedView, "(pinned · press enter to chat)") {
		t.Errorf("Expected view to show pinned snippet fallback")
	}

	// 2. Incoming message arrives for an UNPINNED chat (Charlie)
	model.handleIncomingMessage(domain.Message{
		ID:         "UNPINNED_1",
		ChatID:     "333@s.whatsapp.net",
		ChatName:   "Charlie",
		Sender:     "333@s.whatsapp.net",
		SenderName: "Charlie",
		Timestamp:  time.Now(),
		Body:       "Hey watui",
	})

	// Pinned chats should remain at index 0 and 1, unpinned at index 2
	if len(model.chatOrder) != 3 {
		t.Fatalf("Expected 3 chats in list, got %d", len(model.chatOrder))
	}
	if !model.unreadChats[model.chatOrder[0]].IsPinned {
		t.Errorf("Expected chat at index 0 to be pinned")
	}
	if !model.unreadChats[model.chatOrder[1]].IsPinned {
		t.Errorf("Expected chat at index 1 to be pinned")
	}
	if model.unreadChats[model.chatOrder[2]].IsPinned {
		t.Errorf("Expected chat at index 2 to be unpinned")
	}

	// 3. Message arrives for pinned Work Team
	model.handleIncomingMessage(domain.Message{
		ID:         "WORK_1",
		ChatID:     "Work Team",
		ChatName:   "Work Team",
		Sender:     "boss@s.whatsapp.net",
		SenderName: "Boss",
		Timestamp:  time.Now(),
		Body:       "Sprint planning at 10",
	})

	workChat := model.unreadChats["Work Team"]
	if len(workChat.Messages) != 1 {
		t.Errorf("Expected 1 unread message in Work Team, got %d", len(workChat.Messages))
	}

	// 4. Dismiss unread on Work Team: messages cleared, but chat STAYS pinned at top!
	model.dismissUnread("Work Team")
	if len(workChat.Messages) != 0 {
		t.Errorf("Expected messages cleared after dismiss")
	}
	if len(model.chatOrder) != 3 {
		t.Errorf("Expected pinned chat to stay in list after dismiss, len=%d", len(model.chatOrder))
	}

	// 5. Open pinned chat with Enter: enters chat view
	model.cursor = 0
	model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewChat {
		t.Errorf("Expected view to transition to ViewChat, got %v", model.view)
	}
	if model.activeChatID != model.chatOrder[0] {
		t.Errorf("Expected activeChatID to match selected pinned chat")
	}
}

func TestPinnedAndHiddenByJID(t *testing.T) {
	adapter := &mockAdapter{}
	cfg := &config.Config{
		Pin: []string{
			"120363311130744191@g.us",
			"919635706699@s.whatsapp.net",
		},
		Hide: []string{
			"120363999999999999@g.us",
			"+91 98765 43210",
		},
	}
	model := NewModel(context.Background(), adapter, cfg)
	model.width = 100
	model.height = 30

	// Initially, pinned chats exist
	if len(model.chatOrder) != 2 {
		t.Fatalf("Expected 2 pinned chats, got %d", len(model.chatOrder))
	}

	// Now contacts load
	contacts := []domain.Contact{
		{
			JID:     "120363311130744191@g.us",
			Name:    "Dev Team",
			IsGroup: true,
		},
		{
			JID:      "919635706699@s.whatsapp.net",
			Name:     "Alice Partner",
			PushName: "Alice",
		},
	}
	model.Update(contactsLoadedMsg(contacts))

	// Names should now be resolved
	devChat := model.unreadChats["120363311130744191@g.us"]
	if devChat == nil || devChat.Name != "Dev Team" {
		t.Fatalf("Expected Dev Team name resolution, got: %+v", devChat)
	}
	aliceChat := model.unreadChats["919635706699@s.whatsapp.net"]
	if aliceChat == nil || aliceChat.Name != "Alice Partner" {
		t.Fatalf("Expected Alice Partner name resolution, got: %+v", aliceChat)
	}

	// Verify view rendering
	view := model.renderUnreadListView()
	joinedView := strings.Join(view, "\n")
	if !strings.Contains(joinedView, "* [Group] Dev Team") {
		t.Errorf("Expected view to show '* [Group] Dev Team', got:\n%s", joinedView)
	}
	if !strings.Contains(joinedView, "* Alice Partner") {
		t.Errorf("Expected view to show '* Alice Partner', got:\n%s", joinedView)
	}

	// Incoming message to pinned group (even with device suffix :1@g.us)
	model.handleIncomingMessage(domain.Message{
		ID:         "DEV_MSG_1",
		ChatID:     "120363311130744191:1@g.us",
		ChatName:   "Dev Team",
		Sender:     "bob@s.whatsapp.net",
		SenderName: "Bob",
		Timestamp:  time.Now(),
		Body:       "PR merged",
	})

	if len(devChat.Messages) != 1 {
		t.Errorf("Expected 1 message in devChat, got %d", len(devChat.Messages))
	}

	// Incoming message to hidden JID
	model.handleIncomingMessage(domain.Message{
		ID:         "HIDDEN_1",
		ChatID:     "120363999999999999@g.us",
		ChatName:   "Spam Group",
		Sender:     "spammer@s.whatsapp.net",
		SenderName: "Spammer",
		Timestamp:  time.Now(),
		Body:       "Spam notification",
	})
	if len(model.chatOrder) != 2 {
		t.Errorf("Expected hidden group JID to be ignored, got %d chats", len(model.chatOrder))
	}

	// Incoming message to hidden phone number formatted with country code
	model.handleIncomingMessage(domain.Message{
		ID:         "HIDDEN_2",
		ChatID:     "919876543210@s.whatsapp.net",
		ChatName:   "Promotions",
		Sender:     "919876543210@s.whatsapp.net",
		SenderName: "Promo",
		Timestamp:  time.Now(),
		Body:       "Claim discount",
	})
	if len(model.chatOrder) != 2 {
		t.Errorf("Expected hidden phone to be ignored, got %d chats", len(model.chatOrder))
	}
}

func TestPinnedAndMutedChat(t *testing.T) {
	adapter := &mockAdapter{}
	cfg := &config.Config{
		Pin: []string{
			"Work Chat",
		},
		Mute: []string{
			"Work Chat",
		},
	}
	model := NewModel(context.Background(), adapter, cfg)
	model.width = 100
	model.height = 30

	contacts := []domain.Contact{
		{
			JID:  "work123@s.whatsapp.net",
			Name: "Work Chat",
		},
	}
	model.Update(contactsLoadedMsg(contacts))

	chat := model.unreadChats["work123@s.whatsapp.net"]
	if chat == nil {
		t.Fatalf("Expected pinned Work Chat to exist")
	}
	if !chat.IsPinned {
		t.Errorf("Expected chat to be pinned")
	}
	if !chat.IsMuted {
		t.Errorf("Expected chat to be muted")
	}

	view := model.renderUnreadListView()
	joinedView := strings.Join(view, "\n")
	if !strings.Contains(joinedView, "* [Muted] Work Chat") {
		t.Errorf("Expected view to show '* [Muted] Work Chat', got:\n%s", joinedView)
	}
}

func TestMediaPreviewKeybindings(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// Add an unread chat with two media messages
	model.handleIncomingMessage(domain.Message{
		ID:         "IMG_001",
		ChatID:     "12345@s.whatsapp.net",
		ChatName:   "Friend",
		Sender:     "12345@s.whatsapp.net",
		SenderName: "Friend",
		Timestamp:  time.Now().Add(-1 * time.Minute),
		Type:       domain.MessageTypeImage,
		Body:       "[Image] First photo",
	})
	model.handleIncomingMessage(domain.Message{
		ID:         "VID_002",
		ChatID:     "12345@s.whatsapp.net",
		ChatName:   "Friend",
		Sender:     "12345@s.whatsapp.net",
		SenderName: "Friend",
		Timestamp:  time.Now(),
		Type:       domain.MessageTypeVideo,
		Body:       "[Video] Vacation clip",
	})

	if len(model.chatOrder) != 1 {
		t.Fatalf("Expected 1 chat, got %d", len(model.chatOrder))
	}

	// 1. In ViewUnreadList: 'p' is no longer a preview hotkey
	pCmd := model.updateUnreadList(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	if pCmd != nil {
		t.Errorf("Expected 'p' to not trigger preview in unread list")
	}

	// 'alt+p' triggers preview in unread list
	altPCmd := model.updateUnreadList(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}, Alt: true})
	if altPCmd == nil {
		t.Errorf("Expected non-nil cmd when pressing alt+p on media chat")
	}
	if !strings.Contains(model.previewStatus, "Downloading video") {
		t.Errorf("Expected previewStatus to indicate downloading video, got %q", model.previewStatus)
	}

	// Simulate media preview success message
	model.Update(mediaPreviewSuccessMsg{Path: "/tmp/mock_media.mp4"})
	if model.previewStatus != "" {
		t.Errorf("Expected no lingering preview status, got %q", model.previewStatus)
	}
	if !model.confirmSave {
		t.Errorf("Expected confirmSave to be true after preview success")
	}

	// Pressing 'n' declines saving to Downloads
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if model.confirmSave {
		t.Errorf("Expected confirmSave to be false after declining")
	}

	// 2. Open chat to enter ViewChat
	model.updateUnreadList(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewChat {
		t.Fatalf("Expected view to be ViewChat, got %v", model.view)
	}

	// ctrl+p is no longer a preview hotkey
	ctrlPCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlP})
	if ctrlPCmd != nil {
		t.Errorf("Expected ctrl+p to not trigger preview in chat view")
	}

	// Check media navigation: initially pointing to latest (index 1 / 2)
	mediaIndices := model.getChatMediaIndices()
	if len(mediaIndices) != 2 {
		t.Fatalf("Expected 2 media messages, got %d", len(mediaIndices))
	}
	if model.selectedMediaIdx != 1 {
		t.Errorf("Expected selectedMediaIdx to default to 1, got %d", model.selectedMediaIdx)
	}

	// Navigate to previous media using Alt+K (Alt+Shift+k)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'K'}, Alt: true})
	if model.selectedMediaIdx != 0 {
		t.Errorf("Expected selectedMediaIdx to be 0 after Alt+K, got %d", model.selectedMediaIdx)
	}

	// Press 'p' while hovering to preview the first media (image)
	chatPCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	if chatPCmd == nil {
		t.Errorf("Expected non-nil cmd when pressing 'p' on media message")
	}
	if !strings.Contains(model.previewStatus, "Downloading image") {
		t.Errorf("Expected previewStatus to indicate downloading image, got %q", model.previewStatus)
	}

	// Simulate preview success and save confirmation with 'y'
	tmpFile := filepath.Join(t.TempDir(), "test_preview.jpg")
	_ = os.WriteFile(tmpFile, []byte("fake image data"), 0644)
	model.Update(mediaPreviewSuccessMsg{Path: tmpFile})

	if !model.confirmSave {
		t.Errorf("Expected confirmSave to be true")
	}

	// Confirm save with 'y'
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if model.confirmSave {
		t.Errorf("Expected confirmSave to be reset to false")
	}
	if !strings.Contains(model.previewStatus, "Saved to") {
		t.Errorf("Expected previewStatus to say 'Saved to...', got %q", model.previewStatus)
	}

	// Test Alt+X stops media playback
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}, Alt: true})
	if !strings.Contains(model.previewStatus, "Playback stopped") {
		t.Errorf("Expected previewStatus to say 'Playback stopped', got %q", model.previewStatus)
	}
}

func TestDocumentActionKeybindings(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// Add an unread chat with a Document message
	model.handleIncomingMessage(domain.Message{
		ID:         "DOC_001",
		ChatID:     "12345@s.whatsapp.net",
		ChatName:   "Colleague",
		Sender:     "12345@s.whatsapp.net",
		SenderName: "Colleague",
		Timestamp:  time.Now(),
		Type:       domain.MessageTypeDocument,
		Body:       "[Document: Report.pdf]",
	})

	// 1. In ViewUnreadList: Press Alt+P on the document chat
	altPCmd := model.updateUnreadList(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}, Alt: true})
	// Should NOT download yet; should set confirmDocAction to true
	if altPCmd != nil {
		t.Errorf("Expected nil cmd before user chooses open or save for document")
	}
	if !model.confirmDocAction {
		t.Errorf("Expected confirmDocAction to be true")
	}

	// 2. Pressing 's' chooses to Save to Downloads
	m, saveCmd := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	model = m.(*Model)
	if saveCmd == nil {
		t.Errorf("Expected non-nil saveCmd after pressing 's'")
	}
	if model.confirmDocAction {
		t.Errorf("Expected confirmDocAction to be reset to false after choosing 's'")
	}

	// 3. Open chat to test in ViewChat
	model.updateUnreadList(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewChat {
		t.Fatalf("Expected ViewChat, got %v", model.view)
	}

	// Press Alt+P in ViewChat
	chatAltPCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}, Alt: true})
	if chatAltPCmd != nil {
		t.Errorf("Expected nil cmd before choice in chat view")
	}
	if !model.confirmDocAction {
		t.Errorf("Expected confirmDocAction to be true in chat view")
	}

	// Pressing 'o' chooses to Open
	m2, openCmd := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	model = m2.(*Model)
	if openCmd == nil {
		t.Errorf("Expected non-nil openCmd after pressing 'o'")
	}
	if model.confirmDocAction {
		t.Errorf("Expected confirmDocAction to be reset to false after choosing 'o'")
	}

	// Press Alt+P then 'esc' to cancel before downloading
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}, Alt: true})
	if !model.confirmDocAction {
		t.Errorf("Expected confirmDocAction to be true")
	}
	m3, escCmd := model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	model = m3.(*Model)
	if escCmd != nil {
		t.Errorf("Expected nil cmd on esc cancellation")
	}
	if model.confirmDocAction {
		t.Errorf("Expected confirmDocAction to be false after esc")
	}

	// Press Alt+P then 'w' to choose "Open with"
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}, Alt: true})
	if !model.confirmDocAction {
		t.Errorf("Expected confirmDocAction to be true")
	}
	m4, _ := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	model = m4.(*Model)
	if !model.promptOpenWith {
		t.Errorf("Expected promptOpenWith to be true after pressing 'w'")
	}
	model.openWithInput.SetValue("nvim")
	m5, openWithCmd := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	model = m5.(*Model)
	if model.promptOpenWith {
		t.Errorf("Expected promptOpenWith to be false after pressing Enter")
	}
	if openWithCmd == nil {
		t.Errorf("Expected non-nil openWithCmd after pressing Enter")
	}
}

func TestFileAttachmentAndSending(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// 1. Test parseFileURI
	tmpDir := t.TempDir()
	sampleFile := filepath.Join(tmpDir, "report.pdf")
	_ = os.WriteFile(sampleFile, []byte("pdf content"), 0644)

	path, caption := parseFileURI("file://" + sampleFile + " Annual Report 2026")
	if path != sampleFile {
		t.Errorf("Expected path %q, got %q", sampleFile, path)
	}
	if caption != "Annual Report 2026" {
		t.Errorf("Expected caption 'Annual Report 2026', got %q", caption)
	}

	// Test quoted path with spaces
	quotedInput := fmt.Sprintf("file://\"%s\" Please review ASAP", sampleFile)
	qPath, qCap := parseFileURI(quotedInput)
	if qPath != sampleFile {
		t.Errorf("Expected qPath %q, got %q", sampleFile, qPath)
	}
	if qCap != "Please review ASAP" {
		t.Errorf("Expected qCap 'Please review ASAP', got %q", qCap)
	}

	// 2. Test sending attachment in ViewChat
	model.activeChatID = "12345@s.whatsapp.net"
	model.view = ViewChat
	model.input.SetValue("file://" + sampleFile + " Sent via Watui")

	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd for Enter with file:// attachment")
	}
	msg := cmd()
	sent, ok := msg.(messageSentMsg)
	if !ok {
		t.Fatalf("Expected messageSentMsg, got %T: %v", msg, msg)
	}
	if sent.Type != domain.MessageTypeDocument {
		t.Errorf("Expected MessageTypeDocument, got %v", sent.Type)
	}
	if !strings.Contains(sent.Body, "report.pdf") {
		t.Errorf("Expected sent.Body to contain filename, got %q", sent.Body)
	}
	if !strings.Contains(sent.Body, "Sent via Watui") {
		t.Errorf("Expected sent.Body to contain caption, got %q", sent.Body)
	}

	// 3. Test filePickedMsg updates input box
	m, _ := model.Update(filePickedMsg{Path: sampleFile})
	updatedModel := m.(*Model)
	if !strings.HasPrefix(updatedModel.input.Value(), "file://"+sampleFile) {
		t.Errorf("Expected input to have file:// prefix, got %q", updatedModel.input.Value())
	}
}

func TestSendingStatusAndFilePickerConfig(t *testing.T) {
	ctx := context.Background()
	mock := &mockAdapter{}
	cfg := &config.Config{
		FilePicker: "echo /tmp/picked_by_custom_cmd.txt",
	}
	model := NewModel(ctx, mock, cfg)
	model.activeChatID = "12345@s.whatsapp.net"
	model.view = ViewChat

	// 1. When Enter is pressed on input, previewStatus becomes "Sending..."
	model.input.SetValue("hello world")
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd on Enter")
	}
	if model.previewStatus != "Sending..." {
		t.Errorf("Expected previewStatus to be 'Sending...', got %q", model.previewStatus)
	}

	// 2. When messageSentMsg arrives, previewStatus is cleared
	sentMsg := cmd()
	m, _ := model.Update(sentMsg)
	updated := m.(*Model)
	if updated.previewStatus != "" {
		t.Errorf("Expected previewStatus to be cleared after messageSentMsg, got %q", updated.previewStatus)
	}

	// 3. When sendErrMsg arrives, previewStatus is also cleared
	model.previewStatus = "Sending..."
	m, _ = model.Update(sendErrMsg{ChatID: model.activeChatID, Err: errors.New("network failure")})
	updated = m.(*Model)
	if updated.previewStatus != "" {
		t.Errorf("Expected previewStatus to be cleared after sendErrMsg, got %q", updated.previewStatus)
	}

	// 4. Test custom file picker execution
	pickCmd := model.pickFileCmd()
	res := pickCmd()
	picked, ok := res.(filePickedMsg)
	if !ok {
		t.Fatalf("Expected filePickedMsg from custom file picker, got %T: %v", res, res)
	}
	if picked.Path != "/tmp/picked_by_custom_cmd.txt" {
		t.Errorf("Expected path '/tmp/picked_by_custom_cmd.txt', got %q", picked.Path)
	}

	// 5. Test short brief message on errNoFilePicker
	m, _ = model.Update(filePickErrMsg{Err: errNoFilePicker})
	updated = m.(*Model)
	if updated.previewStatus != "No file picker found" {
		t.Errorf("Expected 'No file picker found', got %q", updated.previewStatus)
	}
	if len(updated.previewStatus) > 30 {
		t.Errorf("Status message too long for compact terminals: %d chars", len(updated.previewStatus))
	}
}

func TestResolvePickerAndTerminalPickerCmd(t *testing.T) {
	// 1. Terminal file picker detection
	cases := []struct {
		cmd          string
		expectedType string
		isTerm       bool
	}{
		{"yazi", "yazi", true},
		{"yazi --chooser-file=/tmp/foo && cat /tmp/foo", "yazi", true},
		{"ranger", "ranger", true},
		{"lf", "lf", true},
		{"nnn", "nnn", true},
		{"fzf", "fzf", true},
		{"zenity --file-selection", "", false},
		{"kdialog --getopenfilename", "", false},
	}

	for _, tc := range cases {
		pType, isTerm := resolvePicker(tc.cmd)
		if isTerm != tc.isTerm {
			t.Errorf("Cmd %q: expected isTerm=%v, got %v", tc.cmd, tc.isTerm, isTerm)
		}
		if pType != tc.expectedType {
			t.Errorf("Cmd %q: expected type=%q, got %q", tc.cmd, tc.expectedType, pType)
		}
	}

	// 2. buildTerminalPickerCmd for yazi
	cmd, outPath, err := buildTerminalPickerCmd("yazi", "yazi")
	if err != nil {
		t.Fatalf("buildTerminalPickerCmd failed: %v", err)
	}
	defer func() { _ = os.Remove(outPath) }()

	if cmd.Path != "yazi" && !strings.HasSuffix(cmd.Path, "yazi") {
		t.Errorf("Expected cmd to execute yazi, got %q", cmd.Path)
	}
	hasChooserArg := false
	for _, arg := range cmd.Args {
		if strings.HasPrefix(arg, "--chooser-file=") {
			hasChooserArg = true
			if !strings.Contains(arg, outPath) {
				t.Errorf("Expected --chooser-file to contain outPath, got %q", arg)
			}
		}
	}
	if !hasChooserArg {
		t.Errorf("Expected --chooser-file arg in %v", cmd.Args)
	}

	// ranger should use --choosefiles= (plural)
	rCmd, rOut, rErr := buildTerminalPickerCmd("ranger", "ranger")
	if rErr != nil {
		t.Fatalf("buildTerminalPickerCmd ranger failed: %v", rErr)
	}
	defer func() { _ = os.Remove(rOut) }()
	hasChooseFiles := false
	for _, arg := range rCmd.Args {
		if strings.HasPrefix(arg, "--choosefiles=") {
			hasChooseFiles = true
		}
	}
	if !hasChooseFiles {
		t.Errorf("Expected --choosefiles= in ranger args: %v", rCmd.Args)
	}

	// fzf should have -m flag
	fCmd, fOut, fErr := buildTerminalPickerCmd("fzf", "fzf")
	if fErr != nil {
		t.Fatalf("buildTerminalPickerCmd fzf failed: %v", fErr)
	}
	defer func() { _ = os.Remove(fOut) }()
	hasMultiFlag := false
	for _, arg := range fCmd.Args {
		if strings.Contains(arg, "-m") {
			hasMultiFlag = true
		}
	}
	if !hasMultiFlag {
		t.Errorf("Expected -m in fzf command: %v", fCmd.Args)
	}
}

func TestMultiFilePickerAndSending(t *testing.T) {
	// 1. Test parsePickedLines
	testRaw := "file1.pdf\r\n\"file 2.png\"\n'file 3.jpg'\n\n"
	lines := parsePickedLines(testRaw)
	if len(lines) != 3 {
		t.Fatalf("Expected 3 parsed lines, got %d: %v", len(lines), lines)
	}
	if lines[0] != "file1.pdf" || lines[1] != "file 2.png" || lines[2] != "file 3.jpg" {
		t.Errorf("Unexpected parsed lines: %v", lines)
	}

	// Test pipe separator (zenity fallback)
	pipeLines := parsePickedLines("/tmp/a.pdf|/tmp/b.pdf")
	if len(pipeLines) != 2 || pipeLines[0] != "/tmp/a.pdf" || pipeLines[1] != "/tmp/b.pdf" {
		t.Errorf("Unexpected pipe parsed lines: %v", pipeLines)
	}

	// 2. Test ParseFileURIs
	tmpDir := t.TempDir()
	f1 := filepath.Join(tmpDir, "report1.pdf")
	f2 := filepath.Join(tmpDir, "report2.pdf")
	f3 := filepath.Join(tmpDir, "doc with spaces.pdf")
	_ = os.WriteFile(f1, []byte("pdf1"), 0644)
	_ = os.WriteFile(f2, []byte("pdf2"), 0644)
	_ = os.WriteFile(f3, []byte("pdf3"), 0644)

	// Multi-line
	multiLineInput := fmt.Sprintf("file://%s\nfile://%s\nHere are both reports", f1, f2)
	files, caption := ParseFileURIs(multiLineInput)
	if len(files) != 2 || files[0] != f1 || files[1] != f2 {
		t.Errorf("Expected files [%s, %s], got %v", f1, f2, files)
	}
	if caption != "Here are both reports" {
		t.Errorf("Expected caption 'Here are both reports', got %q", caption)
	}

	// Quoted paths with spaces
	quotedInput := fmt.Sprintf("file://%s\nfile://\"%s\"\nPlease review them", f1, f3)
	qFiles, qCap := ParseFileURIs(quotedInput)
	if len(qFiles) != 2 || qFiles[0] != f1 || qFiles[1] != f3 {
		t.Errorf("Expected qFiles [%s, %s], got %v", f1, f3, qFiles)
	}
	if qCap != "Please review them" {
		t.Errorf("Expected qCap 'Please review them', got %q", qCap)
	}

	// Single line multi-file
	singleLineInput := fmt.Sprintf("file://%s file://%s Combined reports", f1, f2)
	sFiles, sCap := ParseFileURIs(singleLineInput)
	if len(sFiles) != 2 || sFiles[0] != f1 || sFiles[1] != f2 {
		t.Errorf("Expected sFiles [%s, %s], got %v", f1, f2, sFiles)
	}
	if sCap != "Combined reports" {
		t.Errorf("Expected sCap 'Combined reports', got %q", sCap)
	}

	// 3. Test Model with multi-file attachment and sending
	mock := &mockAdapter{}
	model := NewModel(context.Background(), mock)
	model.activeChatID = "12345@s.whatsapp.net"
	model.view = ViewChat

	// Receive filePickedMsg with multiple paths
	m, _ := model.Update(filePickedMsg{
		Paths: []string{f1, f2, f3},
	})
	updated := m.(*Model)
	if !strings.Contains(updated.previewStatus, "Attached 3 files") {
		t.Errorf("Expected previewStatus to mention 'Attached 3 files', got %q", updated.previewStatus)
	}
	inputVal := updated.input.Value()
	if !strings.Contains(inputVal, f1) || !strings.Contains(inputVal, f2) || !strings.Contains(inputVal, f3) {
		t.Errorf("Expected input to contain all 3 file paths, got %q", inputVal)
	}

	// Add caption to the input
	updated.input.InsertString("Monthly summaries")

	// Press Enter to send
	cmd := updated.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd on Enter for multi-file send")
	}
	msg := cmd()
	multiSent, ok := msg.(multiMessagesSentMsg)
	if !ok {
		t.Fatalf("Expected multiMessagesSentMsg, got %T: %v", msg, msg)
	}
	if len(multiSent) != 3 {
		t.Fatalf("Expected 3 sent messages, got %d", len(multiSent))
	}
	if !strings.Contains(multiSent[0].Body, "Monthly summaries") {
		t.Errorf("Expected first message to have caption 'Monthly summaries', got %q", multiSent[0].Body)
	}

	// Process multiMessagesSentMsg in Update
	m2, _ := updated.Update(multiSent)
	finalModel := m2.(*Model)
	if len(finalModel.activeMsgs) != 3 {
		t.Errorf("Expected activeMsgs to have 3 messages, got %d", len(finalModel.activeMsgs))
	}

	// 4. Test appending additional files via Alt+F
	singlePickModel := NewModel(context.Background(), mock)
	singlePickModel.activeChatID = "12345@s.whatsapp.net"
	singlePickModel.view = ViewChat

	mFirst, _ := singlePickModel.Update(filePickedMsg{Paths: []string{f1}})
	mFirstModel := mFirst.(*Model)
	if !strings.Contains(mFirstModel.input.Value(), f1) {
		t.Errorf("Expected f1 in input, got %q", mFirstModel.input.Value())
	}

	// Pick second file while first is already attached
	mSecond, _ := mFirstModel.Update(filePickedMsg{Paths: []string{f2}})
	mSecondModel := mSecond.(*Model)
	val := mSecondModel.input.Value()
	if !strings.Contains(val, f1) || !strings.Contains(val, f2) {
		t.Errorf("Expected both f1 and f2 in input after second pick, got %q", val)
	}
	if !strings.Contains(mSecondModel.previewStatus, "Attached 2 files") {
		t.Errorf("Expected previewStatus 'Attached 2 files', got %q", mSecondModel.previewStatus)
	}
}

func TestChatHeaderDisplaysJIDOnlyInChatWindow(t *testing.T) {
	adapter := &mockAdapter{}
	m := NewModel(context.Background(), adapter)
	m.width = 80
	m.height = 24

	testJID := "919007088779-1525273602@g.us"
	m.activeChatID = testJID
	m.activeName = "Special Group"

	// 1. In ViewUnreadList: JID should NOT appear
	m.view = ViewUnreadList
	unreadView := m.View()
	if strings.Contains(unreadView, testJID) {
		t.Errorf("JID %q should NOT appear in ViewUnreadList", testJID)
	}

	// 2. In ViewContactPicker: JID should NOT appear
	m.view = ViewContactPicker
	contactView := m.View()
	if strings.Contains(contactView, testJID) {
		t.Errorf("JID %q should NOT appear in ViewContactPicker", testJID)
	}

	// 3. In ViewChat: JID MUST appear in the top-right header
	m.view = ViewChat
	chatLines := m.renderChatView()
	if len(chatLines) == 0 {
		t.Fatalf("Expected non-empty chat lines")
	}
	headerLine := chatLines[0]
	if !strings.Contains(headerLine, testJID) {
		t.Errorf("Expected chat header to contain JID %q, got: %s", testJID, headerLine)
	}
	if !strings.Contains(headerLine, "Special Group") {
		t.Errorf("Expected chat header to contain active name, got: %s", headerLine)
	}
}

func TestPinnedGroupJIDResolution(t *testing.T) {
	groupJID := "919007088779-1525273602@g.us"
	cfg := &config.Config{
		Pin: []string{groupJID},
	}

	var requestedJIDs []string
	// Custom adapter tracking EnsureGroupNames
	adapterTracker := &mockGroupAdapter{
		onEnsure: func(jids []string) {
			requestedJIDs = append(requestedJIDs, jids...)
		},
	}

	m := NewModel(context.Background(), adapterTracker, cfg)

	// 1. Initial pinned chat name must NOT be raw JID with "@g.us"
	chat, ok := m.unreadChats[groupJID]
	if !ok {
		t.Fatalf("Expected pinned chat for %s", groupJID)
	}
	if strings.Contains(chat.Name, "@g.us") {
		t.Errorf("Pinned chat name must NOT contain '@g.us', got %q", chat.Name)
	}
	if chat.Name != "Group (919007088779-1525273602)" {
		t.Errorf("Expected fallback 'Group (919007088779-1525273602)', got %q", chat.Name)
	}

	// 2. EnsureGroupNames should have been requested
	if len(requestedJIDs) != 1 || requestedJIDs[0] != groupJID {
		t.Errorf("Expected EnsureGroupNames with %s, got %v", groupJID, requestedJIDs)
	}

	// 3. Now simulate contacts update providing the real group name
	m.Update(contactsLoadedMsg([]domain.Contact{
		{
			JID:     groupJID,
			Name:    "Family Vacation 2024",
			IsGroup: true,
		},
	}))

	updatedChat := m.unreadChats[groupJID]
	if updatedChat.Name != "Family Vacation 2024" {
		t.Errorf("Expected updated chat name 'Family Vacation 2024', got %q", updatedChat.Name)
	}

	// 4. Also verify group names containing '@' (like "1️⃣ 2027-Kareer School @ CSE") are accepted
	specialGroupJID := "120363336014495861@g.us"
	m.Update(contactsLoadedMsg([]domain.Contact{
		{
			JID:     specialGroupJID,
			Name:    "1️⃣ 2027-Kareer School @ CSE",
			IsGroup: true,
		},
	}))
	resolvedName, isGrp := m.resolveChatName(specialGroupJID, "", "")
	if resolvedName != "1️⃣ 2027-Kareer School @ CSE" || !isGrp {
		t.Errorf("Expected '1️⃣ 2027-Kareer School @ CSE', got %q (isGroup=%v)", resolvedName, isGrp)
	}
}

func TestIsRealChatName(t *testing.T) {
	tests := []struct {
		name     string
		chatID   string
		expected bool
	}{
		{"", "123@s.whatsapp.net", false},
		{"123@s.whatsapp.net", "123@s.whatsapp.net", false},
		{"120363336014495861@g.us", "120363336014495861@g.us", false},
		{"Group (120363336014495861)", "120363336014495861@g.us", false},
		{"120363336014495861", "120363336014495861@g.us", false},
		{"919007088779-1525273602", "919007088779-1525273602@g.us", false},
		{"1️⃣ 2027-Kareer School @ CSE", "120363336014495861@g.us", true},
		{"Tech Team @ HQ", "120363999999999999@g.us", true},
		{"Alice Smith", "1234567890@s.whatsapp.net", true},
	}
	for _, tt := range tests {
		got := isRealChatName(tt.name, tt.chatID)
		if got != tt.expected {
			t.Errorf("isRealChatName(%q, %q) = %v; want %v", tt.name, tt.chatID, got, tt.expected)
		}
	}
}

type mockGroupAdapter struct {
	mockAdapter
	onEnsure func(jids []string)
}

func (m *mockGroupAdapter) EnsureGroupNames(ctx context.Context, jids []string) {
	if m.onEnsure != nil {
		m.onEnsure(jids)
	}
}

func TestContactPickerShowsAllAndFiltersAll(t *testing.T) {
	adapter := &mockAdapter{}
	m := NewModel(context.Background(), adapter)

	// Create 60 contacts
	var allContacts []domain.Contact
	for i := 1; i <= 60; i++ {
		allContacts = append(allContacts, domain.Contact{
			JID:     fmt.Sprintf("user%d@s.whatsapp.net", i),
			Name:    fmt.Sprintf("Contact %02d", i),
			IsGroup: false,
		})
	}
	// Add 5 groups
	for i := 1; i <= 5; i++ {
		allContacts = append(allContacts, domain.Contact{
			JID:     fmt.Sprintf("120363000%d@g.us", i),
			Name:    fmt.Sprintf("Group Alpha %d", i),
			IsGroup: true,
		})
	}

	m.contacts = allContacts

	// 1. Empty filter should show all 65 contacts/groups, not truncated to 40
	m.filterContacts("")
	if len(m.filteredList) != 65 {
		t.Errorf("Expected 65 contacts in filtered list, got %d", len(m.filteredList))
	}

	// 2. Search query matching all 60 contacts ("contact") should return all 60, not capped at 40
	m.filterContacts("contact")
	if len(m.filteredList) != 60 {
		t.Errorf("Expected 60 matching contacts, got %d", len(m.filteredList))
	}

	// 3. Search query matching groups ("alpha") should return all 5 groups
	m.filterContacts("alpha")
	if len(m.filteredList) != 5 {
		t.Errorf("Expected 5 matching groups, got %d", len(m.filteredList))
	}
}

func TestArchivedChatsFilteringAndToggle(t *testing.T) {
	adapter := &mockAdapter{
		archivedChats: map[string]bool{
			"archived_group@g.us": true,
		},
	}
	m := NewModel(context.Background(), adapter)
	m.width = 80
	m.height = 24

	// Message 1 to active chat
	m.handleIncomingMessage(domain.Message{
		ID:         "M1",
		ChatID:     "normal@s.whatsapp.net",
		ChatName:   "Active Friend",
		Body:       "Hello active",
		Timestamp:  time.Now(),
		Sender:     "normal@s.whatsapp.net",
		SenderName: "Active Friend",
	})

	// Message 2 to archived group
	m.handleIncomingMessage(domain.Message{
		ID:         "M2",
		ChatID:     "archived_group@g.us",
		ChatName:   "Archived High Volume",
		Body:       "Spam update",
		Timestamp:  time.Now(),
		Sender:     "sender@s.whatsapp.net",
		SenderName: "Group Member",
	})

	// 1. By default, showArchived is false: only normal chat is in chatOrder
	if len(m.chatOrder) != 1 {
		t.Fatalf("Expected 1 visible chat in unread list, got %d", len(m.chatOrder))
	}
	if m.chatOrder[0] != "normal@s.whatsapp.net" {
		t.Errorf("Expected active chat in unread list, got %s", m.chatOrder[0])
	}

	viewStr := strings.Join(m.renderUnreadListView(), "\n")
	if !strings.Contains(viewStr, "Active Friend") {
		t.Errorf("Expected 'Active Friend' in unread list view")
	}
	if strings.Contains(viewStr, "Archived High Volume") {
		t.Errorf("Archived chat should NOT appear in default unread list view")
	}
	if !strings.Contains(viewStr, "[a] 1 archived") {
		t.Errorf("Expected '[a] 1 archived' badge in header, got view:\n%s", viewStr)
	}

	// 2. Press 'a' to toggle into archived view
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if !m.showArchived {
		t.Fatalf("Expected showArchived to be true after pressing 'a'")
	}
	if len(m.chatOrder) != 1 {
		t.Fatalf("Expected 1 chat in archived list, got %d", len(m.chatOrder))
	}
	if m.chatOrder[0] != "archived_group@g.us" {
		t.Errorf("Expected archived chat in archived list, got %s", m.chatOrder[0])
	}

	archivedViewStr := strings.Join(m.renderUnreadListView(), "\n")
	if !strings.Contains(archivedViewStr, "Archived High Volume") {
		t.Errorf("Expected 'Archived High Volume' in archived list view, got:\n%s", archivedViewStr)
	}
	if strings.Contains(archivedViewStr, "Active Friend") {
		t.Errorf("Active unread chat should NOT appear in archived list view")
	}
	if !strings.Contains(archivedViewStr, "[ARCHIVED CHATS]") {
		t.Errorf("Expected '[ARCHIVED CHATS]' in header, got view:\n%s", archivedViewStr)
	}

	// 3. Press 'esc' to toggle back to unread view
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.showArchived {
		t.Fatalf("Expected showArchived to be false after pressing 'esc'")
	}
	if len(m.chatOrder) != 1 || m.chatOrder[0] != "normal@s.whatsapp.net" {
		t.Errorf("Expected back to active unread chats, got %v", m.chatOrder)
	}
}

func TestArchivedCountMatchesInsideAndOutside(t *testing.T) {
	archivedMap := make(map[string]bool)
	// 17 archived chats that have unread messages
	for i := 1; i <= 17; i++ {
		archivedMap[fmt.Sprintf("archived_%d@g.us", i)] = true
	}
	// 200 other archived chats that have NO unread messages
	for i := 18; i <= 217; i++ {
		archivedMap[fmt.Sprintf("ghost_archived_%d@g.us", i)] = true
	}

	adapter := &mockAdapter{
		archivedChats: archivedMap,
	}
	m := NewModel(context.Background(), adapter)
	m.width = 100
	m.height = 30

	// 17 unread messages arrive for the 17 unread archived chats
	for i := 1; i <= 17; i++ {
		m.handleIncomingMessage(domain.Message{
			ID:         fmt.Sprintf("M_%d", i),
			ChatID:     fmt.Sprintf("archived_%d@g.us", i),
			ChatName:   fmt.Sprintf("Archived Chat %d", i),
			Body:       "Hello unread",
			Timestamp:  time.Now(),
			Sender:     "sender@s.whatsapp.net",
			SenderName: "Sender",
		})
	}

	// In default view: outside shows 17 archived
	viewStr := strings.Join(m.renderUnreadListView(), "\n")
	if !strings.Contains(viewStr, "[a] 17 archived") {
		t.Fatalf("Expected '[a] 17 archived' outside, got view:\n%s", viewStr)
	}

	// Press 'a' to enter archived view
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if !m.showArchived {
		t.Fatalf("Expected showArchived to be true")
	}

	// Inside count MUST match outside count (exactly 17, NOT 217!)
	if len(m.chatOrder) != 17 {
		t.Fatalf("Expected exactly 17 chats in archived unread menu, got %d", len(m.chatOrder))
	}

	archivedViewStr := strings.Join(m.renderUnreadListView(), "\n")
	if !strings.Contains(archivedViewStr, "[ARCHIVED CHATS]") || !strings.Contains(archivedViewStr, "(17)") {
		t.Fatalf("Expected header to show '[ARCHIVED CHATS] (17)', got view:\n%s", archivedViewStr)
	}

	// Ghost chats must not pollute unreadChats
	for i := 18; i <= 217; i++ {
		ghostID := fmt.Sprintf("ghost_archived_%d@g.us", i)
		if _, exists := m.unreadChats[ghostID]; exists {
			t.Errorf("Ghost chat %s should NOT exist in unreadChats", ghostID)
		}
	}
}

func TestArchiveUnarchiveShiftA(t *testing.T) {
	adapter := &mockAdapter{
		archivedChats: make(map[string]bool),
	}
	m := NewModel(context.Background(), adapter)
	m.width = 100
	m.height = 30

	m.handleIncomingMessage(domain.Message{
		ID:         "M1",
		ChatID:     "chat1@s.whatsapp.net",
		ChatName:   "Alice",
		Body:       "Hello from Alice",
		Timestamp:  time.Now().Add(-1 * time.Minute),
		Sender:     "chat1@s.whatsapp.net",
		SenderName: "Alice",
	})
	m.handleIncomingMessage(domain.Message{
		ID:         "M2",
		ChatID:     "chat2@s.whatsapp.net",
		ChatName:   "Bob",
		Body:       "Hello from Bob",
		Timestamp:  time.Now(),
		Sender:     "chat2@s.whatsapp.net",
		SenderName: "Bob",
	})

	if len(m.chatOrder) != 2 {
		t.Fatalf("Expected 2 chats in active unread list, got %d", len(m.chatOrder))
	}

	// Cursor is at 0 (Bob, due to latest timestamp). Move cursor to Alice or archive top chat.
	topChatID := m.chatOrder[0]
	otherChatID := m.chatOrder[1]

	// 1. Press Shift+A ('A') on top chat to archive it
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	time.Sleep(10 * time.Millisecond)

	if !adapter.IsChatArchived(topChatID) {
		t.Errorf("Expected %s to be archived in adapter", topChatID)
	}
	if !m.unreadChats[topChatID].IsArchived {
		t.Errorf("Expected %s to have IsArchived=true in model", topChatID)
	}
	if len(m.chatOrder) != 1 || m.chatOrder[0] != otherChatID {
		t.Errorf("Expected only %s in active list after archiving top chat, got %v", otherChatID, m.chatOrder)
	}

	// 2. Press 'a' to enter archived view
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if !m.showArchived {
		t.Fatalf("Expected to be in archived view")
	}
	if len(m.chatOrder) != 1 || m.chatOrder[0] != topChatID {
		t.Fatalf("Expected %s in archived view, got %v", topChatID, m.chatOrder)
	}

	// 3. Press Shift+A ('A') in archived view to unarchive top chat
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	time.Sleep(10 * time.Millisecond)

	if adapter.IsChatArchived(topChatID) {
		t.Errorf("Expected %s to be unarchived in adapter", topChatID)
	}
	if m.unreadChats[topChatID].IsArchived {
		t.Errorf("Expected %s to have IsArchived=false in model", topChatID)
	}
	if len(m.chatOrder) != 0 {
		t.Errorf("Expected 0 chats in archived view after unarchiving, got %d", len(m.chatOrder))
	}

	// 4. Press 'a' to return to unread list
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if m.showArchived {
		t.Fatalf("Expected to return to active unread view")
	}
	if len(m.chatOrder) != 2 {
		t.Fatalf("Expected both chats back in active unread view, got %d", len(m.chatOrder))
	}
}

func TestRemoteArchiveReflectedInModel(t *testing.T) {
	adapter := &mockAdapter{
		archivedChats: make(map[string]bool),
	}
	m := NewModel(context.Background(), adapter)
	m.width = 100
	m.height = 30

	m.handleIncomingMessage(domain.Message{
		ID:         "M1",
		ChatID:     "friend@s.whatsapp.net",
		ChatName:   "Friend",
		Body:       "Hello",
		Timestamp:  time.Now(),
		Sender:     "friend@s.whatsapp.net",
		SenderName: "Friend",
	})

	if len(m.chatOrder) != 1 || m.chatOrder[0] != "friend@s.whatsapp.net" {
		t.Fatalf("Expected friend in active chat list")
	}

	// 1. WhatsApp official client archives the chat remotely
	adapter.archivedChats["friend@s.whatsapp.net"] = true
	_, _ = m.Update(archiveUpdateMsg{
		ChatID:   "friend@s.whatsapp.net",
		Archived: true,
	})

	// Model should immediately reflect the archived state
	if !m.unreadChats["friend@s.whatsapp.net"].IsArchived {
		t.Errorf("Expected chat to have IsArchived=true")
	}
	if len(m.chatOrder) != 0 {
		t.Errorf("Expected 0 active chats after remote archive, got %d", len(m.chatOrder))
	}

	// In archived view ('a'), chat is present
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if !m.showArchived {
		t.Fatalf("Expected showArchived to be true")
	}
	if len(m.chatOrder) != 1 || m.chatOrder[0] != "friend@s.whatsapp.net" {
		t.Fatalf("Expected friend in archived view")
	}

	// 2. WhatsApp official client unarchives the chat remotely
	adapter.archivedChats["friend@s.whatsapp.net"] = false
	_, _ = m.Update(archiveUpdateMsg{
		ChatID:   "friend@s.whatsapp.net",
		Archived: false,
	})

	// Model should immediately reflect the unarchived state
	if m.unreadChats["friend@s.whatsapp.net"].IsArchived {
		t.Errorf("Expected chat to have IsArchived=false")
	}
	// In archived view, it should no longer be present
	if len(m.chatOrder) != 0 {
		t.Errorf("Expected 0 chats in archived view after remote unarchive, got %d", len(m.chatOrder))
	}

	// Exit archived view back to normal view
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if len(m.chatOrder) != 1 || m.chatOrder[0] != "friend@s.whatsapp.net" {
		t.Fatalf("Expected friend back in normal chat list after remote unarchive")
	}
}

func TestArchiveZeroMessagesChat(t *testing.T) {
	adapter := &mockAdapter{
		archivedChats: make(map[string]bool),
	}
	m := NewModel(context.Background(), adapter)
	m.width = 100
	m.height = 30

	// Pinned chat with 0 unread messages
	m.unreadChats["pinned@s.whatsapp.net"] = &UnreadChat{
		ChatID:   "pinned@s.whatsapp.net",
		Name:     "Pinned Friend",
		IsPinned: true,
	}
	m.sortChatOrderLocked()

	if len(m.chatOrder) != 1 {
		t.Fatalf("Expected 1 chat in active list")
	}

	// Archive with Shift+A
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})

	// Chat should NOT be deleted from m.unreadChats!
	chat, exists := m.unreadChats["pinned@s.whatsapp.net"]
	if !exists || chat == nil {
		t.Fatalf("Expected chat to remain in unreadChats after archiving, even with 0 messages")
	}
	if !chat.IsArchived {
		t.Errorf("Expected chat.IsArchived to be true")
	}
	if chat.IsPinned {
		t.Errorf("Expected chat.IsPinned to be false")
	}
	if len(m.chatOrder) != 0 {
		t.Errorf("Expected active list to be empty after archiving")
	}

	// Press 'a' to enter archived view
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if len(m.chatOrder) != 1 || m.chatOrder[0] != "pinned@s.whatsapp.net" {
		t.Fatalf("Expected archived chat in archived list")
	}

	// Unarchive with Shift+A
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	if chat.IsArchived {
		t.Errorf("Expected chat.IsArchived to be false after unarchiving")
	}

	// Exit archived view
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if len(m.chatOrder) != 1 || m.chatOrder[0] != "pinned@s.whatsapp.net" {
		t.Fatalf("Expected chat back in active list after unarchiving")
	}
}

func TestHelpToggleAndDynamicMediaBinds(t *testing.T) {
	adapter := &mockAdapter{}
	m := NewModel(context.Background(), adapter)
	m.width = 100
	m.height = 30

	// Add two chats: one with media, one text only
	chatWithMedia := &UnreadChat{
		ChatID: "media@s.whatsapp.net",
		Name:   "Media Sender",
		Messages: []domain.Message{
			{ID: "m1", Type: domain.MessageTypeImage, Body: "Photo"},
		},
		LastReceived: time.Now(),
	}
	chatTextOnly := &UnreadChat{
		ChatID: "text@s.whatsapp.net",
		Name:   "Text Sender",
		Messages: []domain.Message{
			{ID: "t1", Type: domain.MessageTypeText, Body: "Hello"},
		},
		LastReceived: time.Now().Add(-time.Minute),
	}

	m.unreadChats["media@s.whatsapp.net"] = chatWithMedia
	m.unreadChats["text@s.whatsapp.net"] = chatTextOnly
	m.chatOrder = []string{"media@s.whatsapp.net", "text@s.whatsapp.net"}
	m.cursor = 0 // pointing at chatWithMedia

	// 1. By default, view is ViewUnreadList
	if m.view != ViewUnreadList {
		t.Fatalf("Expected ViewUnreadList by default")
	}

	// Pressing '?' should NOT open help or change view (it's removed)
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if m.view != ViewUnreadList {
		t.Fatalf("Expected view to remain ViewUnreadList after pressing '?'")
	}

	// Dynamic media preview hint SHOULD be present for media chat
	viewLines := m.renderUnreadListView()
	viewStr := strings.Join(viewLines, "\n")
	if !strings.Contains(viewStr, "[Alt+P] Preview Media") {
		t.Errorf("Expected '[Alt+P] Preview Media' to be shown for media chat")
	}

	// Move cursor to text only chat
	m.cursor = 1
	viewLines = m.renderUnreadListView()
	viewStr = strings.Join(viewLines, "\n")
	if strings.Contains(viewStr, "[Alt+P] Preview") {
		t.Errorf("Media preview hint should NOT be shown for chat without media")
	}

	// 2. Press 'ctrl+/' to open the all keybinds menu
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}, Alt: false}) // Note: Bubbletea emits "ctrl+/"
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlUnderscore})                        // Test ctrl+_ as well
	// Direct string update matching
	m.view = ViewUnreadList
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}, Alt: false})
	// Trigger with ctrl+/ string
	m.view = ViewUnreadList
	// Simulate ctrl+/ keymsg
	_ = m.updateKeybindsHelp(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}}) // ensure no crash
	m.prevView = ViewUnreadList
	m.view = ViewKeybindsHelp
	m.keybindScrollOffset = 0

	helpLines := m.renderKeybindsHelpView()
	helpStr := strings.Join(helpLines, "\n")
	if !strings.Contains(helpStr, "Keyboard Shortcuts") {
		t.Errorf("Expected header 'Keyboard Shortcuts', got:\n%s", helpStr)
	}
	if !strings.Contains(helpStr, "NAVIGATION & GLOBAL") {
		t.Errorf("Expected group 'NAVIGATION & GLOBAL' in keybinds menu")
	}

	allHelp := strings.Join(m.getKeybindContentLines(80), "\n")
	if !strings.Contains(allHelp, "CHATS & UNREAD LIST") {
		t.Errorf("Expected group 'CHATS & UNREAD LIST' in keybinds content")
	}
	if !strings.Contains(allHelp, "CHAT WINDOW - COMPOSING & NAVIGATION") {
		t.Errorf("Expected group 'CHAT WINDOW - COMPOSING & NAVIGATION' in keybinds content")
	}
	if !strings.Contains(allHelp, "MESSAGE HOVER MODE") {
		t.Errorf("Expected group 'MESSAGE HOVER MODE' in keybinds content")
	}
	if !strings.Contains(allHelp, "DOCUMENT & MEDIA ACTIONS") {
		t.Errorf("Expected group 'DOCUMENT & MEDIA ACTIONS' in keybinds content")
	}
	if !strings.Contains(allHelp, "CONTACT PICKER / NEW CHAT") {
		t.Errorf("Expected group 'CONTACT PICKER / NEW CHAT' in keybinds content")
	}

	// Test scrolling down and up
	initOffset := m.keybindScrollOffset
	m.updateKeybindsHelp(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if m.keybindScrollOffset != initOffset+1 {
		t.Errorf("Expected keybindScrollOffset to increment to %d, got %d", initOffset+1, m.keybindScrollOffset)
	}
	m.updateKeybindsHelp(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if m.keybindScrollOffset != initOffset {
		t.Errorf("Expected keybindScrollOffset to return to %d, got %d", initOffset, m.keybindScrollOffset)
	}

	// Test closing with Esc
	m.updateKeybindsHelp(tea.KeyMsg{Type: tea.KeyEsc})
	if m.view != ViewUnreadList {
		t.Fatalf("Expected Esc to return view to ViewUnreadList, got %v", m.view)
	}

	// 3. Test opening from ViewChat and returning back
	m.view = ViewChat
	m.prevView = ViewChat
	m.view = ViewKeybindsHelp
	m.updateKeybindsHelp(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if m.view != ViewChat {
		t.Fatalf("Expected 'q' to return view to ViewChat, got %v", m.view)
	}

	// 4. Test opening from ViewContactPicker and returning back
	m.view = ViewContactPicker
	m.prevView = ViewContactPicker
	m.view = ViewKeybindsHelp
	m.updateKeybindsHelp(tea.KeyMsg{Type: tea.KeyEsc})
	if m.view != ViewContactPicker {
		t.Fatalf("Expected Esc to return view to ViewContactPicker, got %v", m.view)
	}

	// 5. Test toggling with Ctrl+H
	m.view = ViewUnreadList
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlH})
	m = updated.(*Model)
	if m.view != ViewKeybindsHelp {
		t.Fatalf("Expected Ctrl+H to open ViewKeybindsHelp, got %v", m.view)
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlH})
	m = updated.(*Model)
	if m.view != ViewUnreadList {
		t.Fatalf("Expected second Ctrl+H to toggle back to ViewUnreadList, got %v", m.view)
	}

	// 6. Test toggling with F1
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyF1})
	m = updated.(*Model)
	if m.view != ViewKeybindsHelp {
		t.Fatalf("Expected F1 to open ViewKeybindsHelp, got %v", m.view)
	}
	m.updateKeybindsHelp(tea.KeyMsg{Type: tea.KeyF1})
	if m.view != ViewUnreadList {
		t.Fatalf("Expected F1 to close ViewKeybindsHelp, got %v", m.view)
	}
}

func TestMultiLineMessageShiftEnter(t *testing.T) {
	adapter := &mockAdapter{}
	m := NewModel(context.Background(), adapter)
	m.width = 80
	m.height = 24
	m.view = ViewChat
	m.activeChatID = "12345@s.whatsapp.net"
	m.activeName = "Tester"
	m.input.Focus()

	// 1. Initial height is 1
	if m.input.Height() != 1 {
		t.Fatalf("Expected initial height to be 1, got %d", m.input.Height())
	}

	// 2. Type "First Line"
	for _, r := range "First Line" {
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if m.input.LineCount() != 1 {
		t.Errorf("Expected 1 line, got %d", m.input.LineCount())
	}

	// 3. Press Shift+Enter
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("shift+enter")})
	if m.input.LineCount() != 2 {
		t.Fatalf("Expected 2 lines after shift+enter, got %d", m.input.LineCount())
	}
	if m.input.Height() != 2 {
		t.Fatalf("Expected input height to be 2, got %d", m.input.Height())
	}

	// 4. Type "Second Line"
	for _, r := range "Second Line" {
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}

	// 5. Also test alt+enter for line 3
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("alt+enter")})
	for _, r := range "Third Line" {
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if m.input.LineCount() != 3 {
		t.Fatalf("Expected 3 lines, got %d", m.input.LineCount())
	}
	if m.input.Height() != 3 {
		t.Fatalf("Expected input height to be 3, got %d", m.input.Height())
	}

	// 6. Verify renderChatView line count never overflows terminal height
	chatLines := m.renderChatView()
	if len(chatLines) > m.height {
		t.Errorf("Chat view rendered %d lines, exceeding terminal height %d", len(chatLines), m.height)
	}
	chatStr := strings.Join(chatLines, "\n")
	if !strings.Contains(chatStr, "First Line") || !strings.Contains(chatStr, "Second Line") || !strings.Contains(chatStr, "Third Line") {
		t.Errorf("Expected multi-line input to be rendered in chat view")
	}

	// 7. Press Enter (without Shift) to send
	m2, sendCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if sendCmd == nil {
		t.Fatalf("Expected sendCmd on enter")
	}
	// Execute sendCmd
	_ = sendCmd()
	if adapter.lastSentText != "First Line\nSecond Line\nThird Line" {
		t.Errorf("Expected sent message to preserve newlines, got: %q", adapter.lastSentText)
	}

	// 8. Verify input collapses back to height 1 and is empty
	model := m2.(*Model)
	if model.input.Value() != "" {
		t.Errorf("Expected input to be reset after send, got %q", model.input.Value())
	}
	if model.input.Height() != 1 {
		t.Errorf("Expected input height to reset to 1 after send, got %d", model.input.Height())
	}
}

func TestChatPersistenceAcrossCloseAndExitCleanup(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// 1. Incoming message from Alice
	aliceID := "alice@s.whatsapp.net"
	msg := domain.Message{
		ID:         "ALICE1",
		ChatID:     aliceID,
		Sender:     aliceID,
		SenderName: "Alice",
		Timestamp:  time.Now(),
		Body:       "Hey watui!",
	}
	model.handleIncomingMessage(msg)

	if len(model.chatOrder) != 1 {
		t.Fatalf("Expected 1 chat in list, got %d", len(model.chatOrder))
	}
	if model.unreadChats[aliceID].UnreadCount != 1 {
		t.Fatalf("Expected 1 unread message, got %d", model.unreadChats[aliceID].UnreadCount)
	}

	// 2. Open chat (Enter)
	m, _ := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	curModel := m.(*Model)
	if curModel.view != ViewChat {
		t.Fatalf("Expected view to be ViewChat, got %v", curModel.view)
	}
	if curModel.unreadChats[aliceID].UnreadCount != 0 {
		t.Errorf("Expected unread count to reset to 0 after opening, got %d", curModel.unreadChats[aliceID].UnreadCount)
	}

	// 3. Send a message to Alice
	sentMsg := domain.Message{
		ID:        "ME1",
		ChatID:    aliceID,
		Sender:    "me@s.whatsapp.net",
		Timestamp: time.Now(),
		IsFromMe:  true,
		Body:      "Hello Alice!",
	}
	m, _ = curModel.Update(messageSentMsg(sentMsg))
	curModel = m.(*Model)
	if len(curModel.activeMsgs) != 2 {
		t.Fatalf("Expected 2 active messages, got %d", len(curModel.activeMsgs))
	}

	// 4. Close chat window (Esc) -> return to ViewUnreadList
	m, _ = curModel.Update(tea.KeyMsg{Type: tea.KeyEsc})
	curModel = m.(*Model)
	if curModel.view != ViewUnreadList {
		t.Fatalf("Expected view to be ViewUnreadList after Esc, got %v", curModel.view)
	}

	// Verify chat is STILL present in chatOrder and unreadChats (persisted!)
	if len(curModel.chatOrder) != 1 {
		t.Fatalf("Expected chat to persist in chatOrder after Esc, got %d chats", len(curModel.chatOrder))
	}
	persistedChat, exists := curModel.unreadChats[aliceID]
	if !exists {
		t.Fatalf("Expected chat %s to exist in unreadChats after Esc", aliceID)
	}
	if len(persistedChat.Messages) != 2 {
		t.Errorf("Expected 2 persisted messages in chat, got %d", len(persistedChat.Messages))
	}
	if persistedChat.UnreadCount != 0 {
		t.Errorf("Expected unread badge count to be 0 for read chat, got %d", persistedChat.UnreadCount)
	}

	// Verify DismissUnread has NOT been called yet while TUI is open
	if len(adapter.dismissedChats) != 0 {
		t.Errorf("DismissUnread should not be called until TUI exits, got %v", adapter.dismissedChats)
	}

	// 5. Open chat again -> verify messages are loaded
	m, _ = curModel.Update(tea.KeyMsg{Type: tea.KeyEnter})
	curModel = m.(*Model)
	if curModel.view != ViewChat {
		t.Fatalf("Expected view to be ViewChat on second open, got %v", curModel.view)
	}
	if len(curModel.activeMsgs) != 2 {
		t.Errorf("Expected 2 active messages when re-opening chat, got %d", len(curModel.activeMsgs))
	}

	// 6. Close chat window again (Esc)
	m, _ = curModel.Update(tea.KeyMsg{Type: tea.KeyEsc})
	curModel = m.(*Model)

	// 7. Exit TUI -> CleanupOnExit is called
	curModel.CleanupOnExit()

	if len(adapter.dismissedChats) != 1 || adapter.dismissedChats[0] != aliceID {
		t.Errorf("Expected DismissUnread to be called for %s on exit, got %v", aliceID, adapter.dismissedChats)
	}
}

func TestChatHistoryCtrlUPagination(t *testing.T) {
	adapter := &mockAdapter{
		historyMessages: make(map[string][]domain.Message),
	}
	chatID := "friend@s.whatsapp.net"
	baseTime := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	// Seed 12 historical messages (H1 to H12, chronological order)
	for i := 1; i <= 12; i++ {
		adapter.historyMessages[chatID] = append(adapter.historyMessages[chatID], domain.Message{
			ID:        fmt.Sprintf("H%d", i),
			ChatID:    chatID,
			Timestamp: baseTime.Add(time.Duration(i) * time.Minute),
			Body:      fmt.Sprintf("Message %d", i),
		})
	}

	persistTrue := true
	cfg := &config.Config{
		PersistChatHistory: &persistTrue,
	}

	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = chatID
	model.activeMsgs = nil

	// 1. First Ctrl+U: loads latest 5 messages (H8 to H12)
	m, cmd := model.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if cmd == nil {
		t.Fatalf("Expected fetchHistoryCmd on Ctrl+U")
	}
	msg := cmd()
	m, _ = m.Update(msg)
	curModel := m.(*Model)

	if len(curModel.activeMsgs) != 5 {
		t.Fatalf("Expected 5 messages loaded, got %d", len(curModel.activeMsgs))
	}
	if curModel.activeMsgs[0].ID != "H8" || curModel.activeMsgs[4].ID != "H12" {
		t.Errorf("Expected H8 to H12, got %s to %s", curModel.activeMsgs[0].ID, curModel.activeMsgs[4].ID)
	}

	// 2. Second Ctrl+U: loads next 5 older messages (H3 to H7)
	m, cmd = curModel.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if cmd == nil {
		t.Fatalf("Expected fetchHistoryCmd on second Ctrl+U")
	}
	msg = cmd()
	m, _ = m.Update(msg)
	curModel = m.(*Model)

	if len(curModel.activeMsgs) != 10 {
		t.Fatalf("Expected 10 messages after second Ctrl+U, got %d", len(curModel.activeMsgs))
	}
	if curModel.activeMsgs[0].ID != "H3" || curModel.activeMsgs[9].ID != "H12" {
		t.Errorf("Expected H3 to H12, got %s to %s", curModel.activeMsgs[0].ID, curModel.activeMsgs[9].ID)
	}

	// 3. Third Ctrl+U: loads remaining 2 older messages (H1, H2)
	m, cmd = curModel.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	msg = cmd()
	m, _ = m.Update(msg)
	curModel = m.(*Model)

	if len(curModel.activeMsgs) != 12 {
		t.Fatalf("Expected 12 messages after third Ctrl+U, got %d", len(curModel.activeMsgs))
	}
	if curModel.activeMsgs[0].ID != "H1" {
		t.Errorf("Expected oldest message to be H1, got %s", curModel.activeMsgs[0].ID)
	}

	// 4. Fourth Ctrl+U: no more messages
	m, cmd = curModel.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	msg = cmd()
	m, _ = m.Update(msg)
	curModel = m.(*Model)

	if curModel.previewStatus != "No more history" {
		t.Errorf("Expected 'No more history', got %q", curModel.previewStatus)
	}
}

func TestChatHistoryAlwaysLoad(t *testing.T) {
	adapter := &mockAdapter{
		historyMessages: make(map[string][]domain.Message),
	}
	chatID := "friend@s.whatsapp.net"
	baseTime := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	for i := 1; i <= 10; i++ {
		adapter.historyMessages[chatID] = append(adapter.historyMessages[chatID], domain.Message{
			ID:        fmt.Sprintf("MSG%d", i),
			ChatID:    chatID,
			Timestamp: baseTime.Add(time.Duration(i) * time.Minute),
			Body:      fmt.Sprintf("History %d", i),
		})
	}

	persistTrue := true
	alwaysLoadTrue := true
	cfg := &config.Config{
		PersistChatHistory:   &persistTrue,
		AlwaysLoadHistory:    &alwaysLoadTrue,
		CycleMsgCountPerChat: 30,
	}

	model := NewModel(context.Background(), adapter, cfg)
	model.unreadChats[chatID] = &UnreadChat{
		ChatID: chatID,
		Name:   "Friend",
	}
	model.chatOrder = []string{chatID}
	model.cursor = 0

	// Open chat via Enter -> should return Batch with history loader
	m, cmd := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("Expected batch command when always-load-history is enabled")
	}

	// Run fetch history cmd
	fetchCmd := model.fetchHistoryCmd(chatID, 30, time.Time{}, true)
	res := fetchCmd()
	m, _ = m.Update(res)
	curModel := m.(*Model)

	if len(curModel.activeMsgs) != 10 {
		t.Fatalf("Expected 10 auto-loaded messages, got %d", len(curModel.activeMsgs))
	}
}

func TestChatMessageHoverNavigationAndActions(t *testing.T) {
	adapter := &mockAdapter{
		archivedChats: make(map[string]bool),
	}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)

	chatID := "friend@s.whatsapp.net"
	msg0 := domain.Message{
		ID:        "msg0",
		ChatID:    chatID,
		Sender:    chatID,
		Body:      "Check https://github.com/Arun0A/watui for the repo",
		Type:      domain.MessageTypeText,
		Timestamp: time.Now().Add(-10 * time.Minute),
	}
	msg1 := domain.Message{
		ID:        "msg1",
		ChatID:    chatID,
		Sender:    chatID,
		Body:      "Here is an image",
		Type:      domain.MessageTypeImage,
		Timestamp: time.Now().Add(-5 * time.Minute),
	}
	msg2 := domain.Message{
		ID:        "msg2",
		ChatID:    chatID,
		Sender:    chatID,
		Body:      "Plain text message",
		Type:      domain.MessageTypeText,
		Timestamp: time.Now().Add(-1 * time.Minute),
	}

	model.unreadChats[chatID] = &UnreadChat{
		ChatID:   chatID,
		Name:     "Friend",
		Messages: []domain.Message{msg0, msg1, msg2},
	}
	model.chatOrder = []string{chatID}
	model.cursor = 0

	// 1. In ViewUnreadList, test that Alt+P previews recent media (msg1) without opening chat
	unreadAltPCmd := model.updateUnreadList(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}, Alt: true})
	if unreadAltPCmd == nil {
		t.Fatalf("Expected Alt+P in ViewUnreadList to return preview cmd for recent media")
	}

	// 2. Open chat
	model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewChat {
		t.Fatalf("Expected ViewChat, got %v", model.view)
	}
	if model.selectedMsgIdx != -1 {
		t.Errorf("Expected selectedMsgIdx to be -1 on chat open, got %d", model.selectedMsgIdx)
	}

	// 3. Alt+P while focused on input box previews most recent media (msg1)
	chatAltPCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}, Alt: true})
	if chatAltPCmd == nil {
		t.Fatalf("Expected Alt+P while focused on input to preview most recent media")
	}

	// 4. Alt+k navigates to every message (starts at bottom: msg2)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}, Alt: true})
	if model.selectedMsgIdx != 2 {
		t.Errorf("Expected selectedMsgIdx to be 2 after Alt+k, got %d", model.selectedMsgIdx)
	}
	if model.input.Focused() {
		t.Errorf("Expected text input to blur when hovering message")
	}
	model.updateChat(tea.KeyMsg{Type: tea.KeyDown})
	if model.selectedMsgIdx != 2 {
		t.Errorf("Expected Down on the newest message to stay at index 2, got %d", model.selectedMsgIdx)
	}

	// 5. 'k' moves up to msg1 (Image media)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if model.selectedMsgIdx != 1 {
		t.Errorf("Expected selectedMsgIdx to be 1 after 'k', got %d", model.selectedMsgIdx)
	}

	// 6. Pressing 'p' on msg1 previews it
	previewCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	if previewCmd == nil {
		t.Errorf("Expected preview cmd when pressing 'p' on media msg1")
	}

	// 7. Move up to msg0 (has link and text)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if model.selectedMsgIdx != 0 {
		t.Errorf("Expected selectedMsgIdx to be 0 after 'k', got %d", model.selectedMsgIdx)
	}
	model.updateChat(tea.KeyMsg{Type: tea.KeyUp})
	if model.selectedMsgIdx != 0 {
		t.Errorf("Expected Up on the oldest message to stay at index 0, got %d", model.selectedMsgIdx)
	}

	// 8. Press 'p' on non-media message (msg0) should not preview
	nonMediaCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	if nonMediaCmd != nil {
		t.Errorf("Expected nil cmd when pressing 'p' on non-media msg")
	}
	if !strings.Contains(model.previewStatus, "no media") {
		t.Errorf("Expected previewStatus to indicate no media, got %q", model.previewStatus)
	}

	// 9. Press 'l' to open link in default browser
	origOpen := openInBrowser
	var openedURLs []string
	openInBrowser = func(u string) error {
		openedURLs = append(openedURLs, u)
		return nil
	}
	defer func() { openInBrowser = origOpen }()

	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	if !strings.Contains(model.previewStatus, "Opened: https://github.com/Arun0A/watui") {
		t.Errorf("Expected previewStatus to indicate opened link, got %q", model.previewStatus)
	}
	if len(openedURLs) != 1 || openedURLs[0] != "https://github.com/Arun0A/watui" {
		t.Errorf("Expected openedURLs to have [https://github.com/Arun0A/watui], got %v", openedURLs)
	}

	// 10. Press 'y' to copy message
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if !strings.Contains(model.previewStatus, "Copied message to clipboard") {
		t.Errorf("Expected previewStatus to indicate copied message, got %q", model.previewStatus)
	}

	// 11. Press 'r' to reply
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if model.replyToMsg == nil || model.replyToMsg.ID != "msg0" {
		t.Fatalf("Expected replyToMsg to be msg0, got %+v", model.replyToMsg)
	}
	if model.selectedMsgIdx != -1 {
		t.Errorf("Expected selectedMsgIdx to be -1 after pressing 'r', got %d", model.selectedMsgIdx)
	}
	if !model.input.Focused() {
		t.Errorf("Expected text input to be focused after pressing 'r'")
	}

	// Check that reply banner renders in View
	viewOutput := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(viewOutput, "Replying to") {
		t.Errorf("Expected chat view to render reply banner, got:\n%s", viewOutput)
	}

	// 12. Send a reply message
	model.input.SetValue("Awesome repo!")
	sendCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if sendCmd != nil {
		_ = sendCmd()
	}
	if adapter.lastSentText != "Awesome repo!" {
		t.Errorf("Expected sent text 'Awesome repo!', got %q", adapter.lastSentText)
	}
	if adapter.lastQuotedID != "msg0" {
		t.Errorf("Expected quoted message ID 'msg0', got %q", adapter.lastQuotedID)
	}
	if model.replyToMsg != nil {
		t.Errorf("Expected replyToMsg to be cleared after sending")
	}

	// 13. Test Esc defocus from hover mode
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}, Alt: true})
	if model.selectedMsgIdx < 0 {
		t.Errorf("Expected selectedMsgIdx >= 0 after Alt+k")
	}
	model.updateChat(tea.KeyMsg{Type: tea.KeyEsc})
	if model.selectedMsgIdx != -1 {
		t.Errorf("Expected selectedMsgIdx to be -1 after Esc, got %d", model.selectedMsgIdx)
	}
	if !model.input.Focused() {
		t.Errorf("Expected text input to be focused after Esc from hover")
	}

	// 14. Test Alt+Shift+K jumps to media only
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'K'}, Alt: true})
	if model.selectedMsgIdx != 1 {
		t.Errorf("Expected Alt+K to jump to media msg1 (idx 1), got %d", model.selectedMsgIdx)
	}
}

func TestMediaJumpingShortcuts(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 80
	model.height = 24

	chatID := "media_test@s.whatsapp.net"
	messages := []domain.Message{
		{ID: "m0", ChatID: chatID, Sender: chatID, Body: "Text 0", Type: domain.MessageTypeText, Timestamp: time.Now().Add(-5 * time.Minute)},
		{ID: "m1", ChatID: chatID, Sender: chatID, Body: "Image 1", Type: domain.MessageTypeImage, Timestamp: time.Now().Add(-4 * time.Minute)},
		{ID: "m2", ChatID: chatID, Sender: chatID, Body: "Text 2", Type: domain.MessageTypeText, Timestamp: time.Now().Add(-3 * time.Minute)},
		{ID: "m3", ChatID: chatID, Sender: chatID, Body: "Audio 3", Type: domain.MessageTypeAudio, Timestamp: time.Now().Add(-2 * time.Minute)},
		{ID: "m4", ChatID: chatID, Sender: chatID, Body: "Text 4", Type: domain.MessageTypeText, Timestamp: time.Now().Add(-1 * time.Minute)},
		{ID: "m5", ChatID: chatID, Sender: chatID, Body: "Video 5", Type: domain.MessageTypeVideo, Timestamp: time.Now()},
	}

	model.unreadChats[chatID] = &UnreadChat{
		ChatID:   chatID,
		Name:     "Media Tester",
		Messages: messages,
	}
	model.chatOrder = []string{chatID}
	model.cursor = 0

	// Open chat
	model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewChat {
		t.Fatalf("Expected ViewChat, got %v", model.view)
	}
	if model.selectedMsgIdx != -1 {
		t.Fatalf("Expected selectedMsgIdx -1 on open, got %d", model.selectedMsgIdx)
	}

	// 1. Alt+M from compose box jumps to latest media (m5, index 5)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}, Alt: true})
	if model.selectedMsgIdx != 5 {
		t.Errorf("Expected Alt+M to jump to m5 (idx 5), got %d", model.selectedMsgIdx)
	}
	if model.input.Focused() {
		t.Errorf("Expected text input to blur on media jump")
	}

	// 2. In hover mode, press 'K' (shift+k) to jump to previous media (m3, idx 3)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'K'}})
	if model.selectedMsgIdx != 3 {
		t.Errorf("Expected 'K' to jump to m3 (idx 3), got %d", model.selectedMsgIdx)
	}

	// 3. Press 'M' (shift+m) to jump to previous media (m1, idx 1)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	if model.selectedMsgIdx != 1 {
		t.Errorf("Expected 'M' to jump to m1 (idx 1), got %d", model.selectedMsgIdx)
	}

	// 4. At first media, pressing 'K' should stay at first media
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'K'}})
	if model.selectedMsgIdx != 1 {
		t.Errorf("Expected 'K' at first media to stay at idx 1, got %d", model.selectedMsgIdx)
	}

	// 5. Press 'J' (shift+j) to jump forward to next media (m3, idx 3)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'J'}})
	if model.selectedMsgIdx != 3 {
		t.Errorf("Expected 'J' to jump forward to m3 (idx 3), got %d", model.selectedMsgIdx)
	}

	// 6. Press 'm' to jump forward to next media (m5, idx 5)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if model.selectedMsgIdx != 5 {
		t.Errorf("Expected 'm' to jump forward to m5 (idx 5), got %d", model.selectedMsgIdx)
	}

	// 7. Press '[' to jump backward to previous media (m3, idx 3)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'['}})
	if model.selectedMsgIdx != 3 {
		t.Errorf("Expected '[' to jump to m3 (idx 3), got %d", model.selectedMsgIdx)
	}

	// 8. Press ']' to jump forward to next media (m5, idx 5)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{']'}})
	if model.selectedMsgIdx != 5 {
		t.Errorf("Expected ']' to jump to m5 (idx 5), got %d", model.selectedMsgIdx)
	}

	// 9. Regular 'k' moves to m4 (Text 4, idx 4)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if model.selectedMsgIdx != 4 {
		t.Errorf("Expected 'k' to move to m4 (idx 4), got %d", model.selectedMsgIdx)
	}

	// 10. While on text message (idx 4), pressing 'K' jumps to previous media (m3, idx 3)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'K'}})
	if model.selectedMsgIdx != 3 {
		t.Errorf("Expected 'K' from text message idx 4 to jump to m3 (idx 3), got %d", model.selectedMsgIdx)
	}

	// 11. Esc back to compose box
	model.updateChat(tea.KeyMsg{Type: tea.KeyEsc})
	if model.selectedMsgIdx != -1 || !model.input.Focused() {
		t.Fatalf("Expected Esc to return to compose box")
	}

	// 12. From compose box, Alt+M jumps back into media hover mode at current media (m3, idx 3)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}, Alt: true})
	if model.selectedMsgIdx != 3 {
		t.Errorf("Expected Alt+M to jump to m3 (idx 3), got %d", model.selectedMsgIdx)
	}

	// 13. While hovering, Alt+Shift+K jumps up to m1 (idx 1)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'K'}, Alt: true})
	if model.selectedMsgIdx != 1 {
		t.Errorf("Expected Alt+Shift+K while hovering to jump to m1 (idx 1), got %d", model.selectedMsgIdx)
	}

	// 14. While hovering, Alt+Shift+J jumps down to m3 (idx 3)
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'J'}, Alt: true})
	if model.selectedMsgIdx != 3 {
		t.Errorf("Expected Alt+Shift+J to jump down to m3 (idx 3), got %d", model.selectedMsgIdx)
	}
}

func TestReplyRenderingWhenQuotedMessageNotVisible(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 80
	model.height = 24
	model.activeChatID = "group_test@g.us"
	model.activeName = "Group Test"
	model.view = ViewChat

	// 1. Message with QuotedText and QuotedSender
	m1 := domain.Message{
		ID:           "msg_reply_1",
		ChatID:       "group_test@g.us",
		Sender:       "user1@s.whatsapp.net",
		SenderName:   "User One",
		Timestamp:    time.Now(),
		Body:         "I agree with that",
		QuotedID:     "not_visible_1",
		QuotedText:   "Let's meet tomorrow",
		QuotedSender: "Alice",
	}

	// 2. Message with only QuotedID and QuotedSender
	m2 := domain.Message{
		ID:           "msg_reply_2",
		ChatID:       "group_test@g.us",
		Sender:       "user2@s.whatsapp.net",
		SenderName:   "User Two",
		Timestamp:    time.Now().Add(time.Minute),
		Body:         "Sure thing",
		QuotedID:     "not_visible_2",
		QuotedSender: "Bob",
	}

	// 3. Message with only QuotedID
	m3 := domain.Message{
		ID:         "msg_reply_3",
		ChatID:     "group_test@g.us",
		Sender:     "user3@s.whatsapp.net",
		SenderName: "User Three",
		Timestamp:  time.Now().Add(2 * time.Minute),
		Body:       "Count me in",
		QuotedID:   "not_visible_3",
	}

	model.activeMsgs = []domain.Message{m1, m2, m3}
	rendered := model.View()

	if !strings.Contains(rendered, "┌─ Alice: Let's meet tomorrow") {
		t.Errorf("Expected render to contain quote '┌─ Alice: Let's meet tomorrow', rendered:\n%s", rendered)
	}

	if !strings.Contains(rendered, "┌─ Replying to Bob") {
		t.Errorf("Expected render to contain quote '┌─ Replying to Bob', rendered:\n%s", rendered)
	}

	if !strings.Contains(rendered, "┌─ [Replying to message]") {
		t.Errorf("Expected render to contain quote '┌─ [Replying to message]', rendered:\n%s", rendered)
	}
}

func TestGroupChatSenderContactNameResolution(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 80
	model.height = 24

	// Load contact with both phone number and LID
	model.setContacts([]domain.Contact{
		{
			JID:  "919007088779@s.whatsapp.net",
			Name: "Dastageer Siddiqui Dastageer",
		},
		{
			JID:  "247403034730498@lid",
			Name: "Dastageer Siddiqui Dastageer",
		},
	})

	// Message with raw LID number as Sender and SenderName
	msg := domain.Message{
		ID:         "msg_group_1",
		ChatID:     "120363394253683284@g.us",
		Sender:     "247403034730498@lid",
		SenderName: "247403034730498",
		Timestamp:  time.Now(),
		Body:       "foooood",
	}

	model.activeChatID = "120363394253683284@g.us"
	model.activeName = "ajeeb bacha with read receipt"
	model.activeMsgs = []domain.Message{msg}
	model.view = ViewChat

	rendered := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(rendered, "Dastageer Siddiqui Dastageer") {
		t.Errorf("Expected chat view to render resolved contact name 'Dastageer Siddiqui Dastageer', got:\n%s", rendered)
	}
	if strings.Contains(rendered, "247403034730498 21:") || strings.Contains(rendered, "247403034730498  ") {
		t.Errorf("Expected chat view NOT to render raw LID number as sender header, got:\n%s", rendered)
	}

	// Test reply bar resolution
	model.replyToMsg = &msg
	replyRendered := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(replyRendered, "Replying to Dastageer Siddiqui Dastageer") {
		t.Errorf("Expected reply bar to show 'Replying to Dastageer Siddiqui Dastageer', got:\n%s", replyRendered)
	}

	// Test unread list snippet prefix
	model.unreadChats = map[string]*UnreadChat{
		"120363394253683284@g.us": {
			ChatID:       "120363394253683284@g.us",
			Name:         "ajeeb bacha with read receipt",
			IsGroup:      true,
			Messages:     []domain.Message{msg},
			LastReceived: time.Now(),
		},
	}
	model.chatOrder = []string{"120363394253683284@g.us"}
	model.view = ViewUnreadList
	inboxRendered := strings.Join(model.renderUnreadListView(), "\n")
	if !strings.Contains(inboxRendered, "Dastageer Siddiqui Dastageer: foooood") {
		t.Errorf("Expected inbox snippet to show 'Dastageer Siddiqui Dastageer: foooood', got:\n%s", inboxRendered)
	}
}

func TestExtractLinksAndOpenInBrowser(t *testing.T) {
	// 1. Test extractLinks function directly
	text := "Check out https://golang.org and https://github.com/Arun0A/watui, also www.example.com/test! And repeat https://golang.org."
	links := extractLinks(text)
	expected := []string{
		"https://golang.org",
		"https://github.com/Arun0A/watui",
		"https://www.example.com/test",
	}
	if len(links) != len(expected) {
		t.Fatalf("Expected %d links, got %d: %v", len(expected), len(links), links)
	}
	for i, exp := range expected {
		if links[i] != exp {
			t.Errorf("Link[%d]: expected %q, got %q", i, exp, links[i])
		}
	}

	// 2. Test opening multiple links when pressing 'l' in hover mode
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 80
	model.height = 24

	multiLinkMsg := domain.Message{
		ID:        "msg_multi_link",
		ChatID:    "test@s.whatsapp.net",
		Sender:    "test@s.whatsapp.net",
		Body:      text,
		Type:      domain.MessageTypeText,
		Timestamp: time.Now(),
	}

	model.activeChatID = "test@s.whatsapp.net"
	model.activeMsgs = []domain.Message{multiLinkMsg}
	model.selectedMsgIdx = 0
	model.view = ViewChat

	origOpen := openInBrowser
	var opened []string
	openInBrowser = func(u string) error {
		opened = append(opened, u)
		return nil
	}
	defer func() { openInBrowser = origOpen }()

	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	if len(opened) != 3 {
		t.Fatalf("Expected 3 opened links, got %d: %v", len(opened), opened)
	}
	if !strings.Contains(model.previewStatus, "Opened 3 links in browser") {
		t.Errorf("Expected previewStatus to indicate 3 opened links, got %q", model.previewStatus)
	}
}

func TestMentionResolutionInChatAndViews(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// Set up contacts including "You" (both phone and LID) and another contact "Alice"
	contacts := []domain.Contact{
		{JID: "919000000000@s.whatsapp.net", Name: "You"},
		{JID: "218227607093431@lid", Name: "You"},
		{JID: "919876543210@s.whatsapp.net", Name: "Alice", PushName: "Alice P"},
	}
	model.setContacts(contacts)

	// 1. Test formatMentions directly
	rawMsg1 := "@218227607093431 hi"
	got1 := model.formatMentions(rawMsg1)
	if got1 != "@You hi" {
		t.Errorf("formatMentions(%q) = %q; want %q", rawMsg1, got1, "@You hi")
	}

	rawMsg2 := "Hello @919876543210, are you here?"
	got2 := model.formatMentions(rawMsg2)
	if got2 != "Hello @Alice, are you here?" {
		t.Errorf("formatMentions(%q) = %q; want %q", rawMsg2, got2, "Hello @Alice, are you here?")
	}

	// Email addresses should not be falsely matched as mentions
	emailMsg := "Contact me at user@example.com or user@123456789.com"
	gotEmail := model.formatMentions(emailMsg)
	if gotEmail != emailMsg {
		t.Errorf("formatMentions(%q) = %q; want %q", emailMsg, gotEmail, emailMsg)
	}

	// 2. Test styleMentionsForDisplay
	styled1 := model.styleMentionsForDisplay(rawMsg1)
	if !strings.Contains(styled1, "You") || !strings.Contains(styled1, "hi") {
		t.Errorf("styleMentionsForDisplay(%q) = %q; expected to contain 'You' and 'hi'", rawMsg1, styled1)
	}

	// 3. Test filterContacts does not expose "You"
	model.filterContacts("")
	for _, c := range model.filteredList {
		if c.Name == "You" {
			t.Errorf("filterContacts(\"\") exposed 'You' as a contact")
		}
	}
	model.filterContacts("you")
	for _, c := range model.filteredList {
		if c.Name == "You" {
			t.Errorf("filterContacts(\"you\") exposed 'You' as a contact")
		}
	}

	// 4. Test renderChatView resolves mention in message body and quote preview
	chatMsg := domain.Message{
		ID:         "msg_mention_1",
		ChatID:     "120363430194759319@g.us",
		Sender:     "919111111111@s.whatsapp.net",
		SenderName: "AAA-Self",
		Body:       "@218227607093431 hi",
		QuotedText: "@919876543210 please check",
		Type:       domain.MessageTypeText,
		Timestamp:  time.Now(),
	}
	model.activeChatID = chatMsg.ChatID
	model.activeMsgs = []domain.Message{chatMsg}
	model.width = 80
	model.height = 24
	model.view = ViewChat

	lines := model.renderChatView()
	fullView := strings.Join(lines, "\n")
	if !strings.Contains(fullView, "You") {
		t.Errorf("renderChatView output does not contain resolved mention 'You':\n%s", fullView)
	}
	if !strings.Contains(fullView, "Alice") {
		t.Errorf("renderChatView output does not contain resolved quote mention 'Alice':\n%s", fullView)
	}
	if strings.Contains(fullView, "@218227607093431") {
		t.Errorf("renderChatView still contains raw LID '@218227607093431':\n%s", fullView)
	}

	// 5. Test renderUnreadListView snippet resolves mentions
	model.unreadChats = map[string]*UnreadChat{
		chatMsg.ChatID: {
			ChatID:      chatMsg.ChatID,
			Name:        "Group test",
			IsGroup:     true,
			UnreadCount: 1,
			Messages:    []domain.Message{chatMsg},
		},
	}
	model.chatOrder = []string{chatMsg.ChatID}
	model.view = ViewUnreadList

	unreadLines := model.renderUnreadListView()
	fullUnread := strings.Join(unreadLines, "\n")
	if !strings.Contains(fullUnread, "AAA-Self: @You hi") {
		t.Errorf("renderUnreadListView output does not contain 'AAA-Self: @You hi':\n%s", fullUnread)
	}

	// 6. Test hover copy 'y' copies formatted mentions
	model.view = ViewChat
	model.selectedMsgIdx = 0

	// Capture clipboard write
	origWriteAll := clipboardWriteAll
	var copiedText string
	clipboardWriteAll = func(text string) error {
		copiedText = text
		return nil
	}
	defer func() { clipboardWriteAll = origWriteAll }()

	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if copiedText != "@You hi" {
		t.Errorf("Hover copy 'y' copied %q; want %q", copiedText, "@You hi")
	}
}

func TestGroupMentionHintsAndCompletion(t *testing.T) {
	adapter := &mockAdapter{
		participants: []domain.Contact{
			{JID: "919876543210@s.whatsapp.net", Name: "Alice Smith"},
			{JID: "919876543211@s.whatsapp.net", Name: "Bob Jones"},
			{JID: "919876543212@s.whatsapp.net", Name: "Charlie"},
		},
	}
	model := NewModel(context.Background(), adapter)
	model.activeChatID = "120363430194759319@g.us"
	model.activeName = "Group test"
	model.view = ViewChat
	model.width = 80
	model.height = 24
	model.groupParticipants = adapter.participants

	// 1. In non-group chat, typing '@' should NOT activate mention hints
	model.activeChatID = "919000000000@s.whatsapp.net"
	model.input.SetValue("@")
	model.updateMentionHints()
	if len(model.mentionHints) != 0 {
		t.Fatalf("Expected 0 hints in 1-on-1 chat, got %d", len(model.mentionHints))
	}

	// 2. In group chat, typing '@' shows all group participants
	model.activeChatID = "120363430194759319@g.us"
	model.input.SetValue("@")
	model.updateMentionHints()
	if len(model.mentionHints) != 3 {
		t.Fatalf("Expected 3 hints for '@', got %d", len(model.mentionHints))
	}

	// 3. renderChatView displays mention hint list vertically below message box
	lines := model.renderChatView()
	fullView := strings.Join(lines, "\n")
	if !strings.Contains(fullView, "@ Mention") {
		t.Errorf("Expected '@ Mention' in renderChatView, got:\n%s", fullView)
	}
	if !strings.Contains(fullView, "Alice Smith") || !strings.Contains(fullView, "Bob Jones") {
		t.Errorf("Expected Alice Smith and Bob Jones in hints bar, got:\n%s", fullView)
	}
	if !strings.Contains(fullView, "▸") {
		t.Errorf("Expected selection pointer '▸' in vertical hints list, got:\n%s", fullView)
	}

	// 4. Filtering by query '@Ali'
	model.input.SetValue("@Ali")
	model.updateMentionHints()
	if len(model.mentionHints) != 1 || model.mentionHints[0].Name != "Alice Smith" {
		t.Fatalf("Expected 1 hint 'Alice Smith' for '@Ali', got %v", model.mentionHints)
	}

	// 5. Ctrl+N and Ctrl+P navigate hints (arrow keys do not hijack mention hints)
	model.input.SetValue("@")
	model.updateMentionHints()
	if model.mentionCursor != 0 {
		t.Errorf("Expected initial cursor 0, got %d", model.mentionCursor)
	}
	model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlN})
	if model.mentionCursor != 1 {
		t.Errorf("Expected cursor 1 after Ctrl+N, got %d", model.mentionCursor)
	}
	model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlP})
	if model.mentionCursor != 0 {
		t.Errorf("Expected cursor 0 after Ctrl+P, got %d", model.mentionCursor)
	}
	// Arrow keys should not alter mention cursor
	model.updateChat(tea.KeyMsg{Type: tea.KeyDown})
	if model.mentionCursor != 0 {
		t.Errorf("Expected cursor 0 (unchanged) after Down arrow, got %d", model.mentionCursor)
	}

	// 6. Tab applies the highlighted mention hint
	model.updateChat(tea.KeyMsg{Type: tea.KeyTab})
	if model.input.Value() != "@Alice Smith " {
		t.Errorf("Expected input to be '@Alice Smith ', got %q", model.input.Value())
	}
	if len(model.mentionHints) != 0 {
		t.Errorf("Expected hints to be cleared after Tab completion, got %d hints", len(model.mentionHints))
	}

	// 7. Esc dismisses hints without sending
	model.input.SetValue("hey @Bo")
	model.updateMentionHints()
	if len(model.mentionHints) != 1 {
		t.Fatalf("Expected 1 hint for '@Bo', got %d", len(model.mentionHints))
	}
	model.updateChat(tea.KeyMsg{Type: tea.KeyEsc})
	if len(model.mentionHints) != 0 {
		t.Errorf("Expected hints to be dismissed on Esc, got %d hints", len(model.mentionHints))
	}
	if model.input.Value() != "hey @Bo" {
		t.Errorf("Expected input to remain 'hey @Bo', got %q", model.input.Value())
	}
}

func TestReactionAssociatedMessageRendering(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.activeChatID = "chat1@s.whatsapp.net"
	model.activeName = "Alice"
	model.view = ViewChat
	model.width = 100
	model.height = 30

	// 1. Initial message from Alice
	origMsg := domain.Message{
		ID:         "msg-101",
		ChatID:     "chat1@s.whatsapp.net",
		Sender:     "chat1@s.whatsapp.net",
		SenderName: "Alice",
		Timestamp:  time.Now().Add(-1 * time.Minute),
		Body:       "Great work on the release!",
		Type:       domain.MessageTypeText,
	}

	// 2. Reaction to msg-101 with explicit QuotedID and QuotedText
	reactionMsg := domain.Message{
		ID:           "react-1",
		ChatID:       "chat1@s.whatsapp.net",
		Sender:       "bob@s.whatsapp.net",
		SenderName:   "Bob",
		Timestamp:    time.Now(),
		Body:         "[Reaction: 🚀]",
		Type:         domain.MessageTypeReaction,
		QuotedID:     "msg-101",
		QuotedText:   "Great work on the release!",
		QuotedSender: "Alice",
	}

	model.activeMsgs = []domain.Message{origMsg, reactionMsg}

	lines := model.renderChatView()
	rendered := strings.Join(lines, "\n")

	if !strings.Contains(rendered, "[Reaction: 🚀]") {
		t.Errorf("Expected [Reaction: 🚀] in chat view, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "┌─ Alice: Great work on the release!") {
		t.Errorf("Expected associated message quote in chat view, got:\n%s", rendered)
	}

	// 3. Reaction where QuotedText is empty but message is found in activeMsgs by QuotedID
	reactionMsg2 := domain.Message{
		ID:           "react-2",
		ChatID:       "chat1@s.whatsapp.net",
		Sender:       "carol@s.whatsapp.net",
		SenderName:   "Carol",
		Timestamp:    time.Now(),
		Body:         "[Reaction: ❤️]",
		Type:         domain.MessageTypeReaction,
		QuotedID:     "msg-101",
		QuotedSender: "Alice",
	}
	model.activeMsgs = []domain.Message{origMsg, reactionMsg2}
	lines2 := model.renderChatView()
	rendered2 := strings.Join(lines2, "\n")
	if !strings.Contains(rendered2, "┌─ Alice: Great work on the release!") {
		t.Errorf("Expected resolved quote from activeMsgs, got:\n%s", rendered2)
	}

	// 4. Reaction where target message is not in history (only sender known)
	reactionMsg3 := domain.Message{
		ID:           "react-3",
		ChatID:       "chat1@s.whatsapp.net",
		Sender:       "carol@s.whatsapp.net",
		SenderName:   "Carol",
		Timestamp:    time.Now(),
		Body:         "[Reaction: 👍]",
		Type:         domain.MessageTypeReaction,
		QuotedID:     "unknown-msg",
		QuotedSender: "Alice",
	}
	model.activeMsgs = []domain.Message{reactionMsg3}
	lines3 := model.renderChatView()
	rendered3 := strings.Join(lines3, "\n")
	if !strings.Contains(rendered3, "┌─ Reacted to Alice") {
		t.Errorf("Expected 'Reacted to Alice' fallback, got:\n%s", rendered3)
	}
}

func TestDisableReactionsInChat(t *testing.T) {
	adapter := &mockAdapter{}
	disableReactions := true
	cfg := &config.Config{
		DisableReactions: &disableReactions,
	}
	model := NewModel(context.Background(), adapter, cfg)
	model.activeChatID = "chat1@s.whatsapp.net"
	model.activeName = "Alice"
	model.view = ViewChat
	model.width = 100
	model.height = 30

	normalMsg := domain.Message{
		ID:         "msg-1",
		ChatID:     "chat1@s.whatsapp.net",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Timestamp:  time.Now(),
		Body:       "Hello world",
		Type:       domain.MessageTypeText,
	}

	reactionMsg := domain.Message{
		ID:         "react-1",
		ChatID:     "chat1@s.whatsapp.net",
		Sender:     "bob@s.whatsapp.net",
		SenderName: "Bob",
		Timestamp:  time.Now(),
		Body:       "[Reaction: 👍]",
		Type:       domain.MessageTypeReaction,
	}

	// 1. Initial snapshot with reactions should filter out reaction messages
	model.Update(unreadsLoadedMsg([]domain.Message{normalMsg, reactionMsg}))
	chat := model.unreadChats["chat1@s.whatsapp.net"]
	if chat == nil {
		t.Fatalf("Expected chat1 in unreadChats")
	}
	for _, m := range chat.Messages {
		if m.Type == domain.MessageTypeReaction {
			t.Errorf("Expected reaction message to be filtered out from unreadChats")
		}
	}

	// 2. Incoming reaction message while viewing chat should be dropped
	model.handleIncomingMessage(reactionMsg)
	for _, m := range model.activeMsgs {
		if m.Type == domain.MessageTypeReaction {
			t.Errorf("Expected incoming reaction message to be dropped from activeMsgs")
		}
	}

	// 3. Opening chat should not include reaction messages
	model.activeMsgs = []domain.Message{normalMsg, reactionMsg}
	lines := model.renderChatView()
	rendered := strings.Join(lines, "\n")
	if strings.Contains(rendered, "[Reaction: 👍]") {
		t.Errorf("Expected reactions to be hidden in renderChatView when disable_reactions=true, got:\n%s", rendered)
	}

	// 4. When disable_reactions=false, reaction is displayed
	enableReactions := false
	model.cfg.DisableReactions = &enableReactions
	linesEnabled := model.renderChatView()
	renderedEnabled := strings.Join(linesEnabled, "\n")
	if !strings.Contains(renderedEnabled, "[Reaction: 👍]") {
		t.Errorf("Expected reactions to be displayed when disable_reactions=false, got:\n%s", renderedEnabled)
	}
}

func TestDisplayEmojiInChatView(t *testing.T) {
	adapter := &mockAdapter{}
	cfg := &config.Config{
		DisplayEmoji: "text",
	}
	model := NewModel(context.Background(), adapter, cfg)
	model.activeChatID = "chat1@s.whatsapp.net"
	model.activeName = "Alice"
	model.view = ViewChat
	model.width = 100
	model.height = 30

	msg1 := domain.Message{
		ID:         "msg-1",
		ChatID:     "chat1@s.whatsapp.net",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice 😀",
		Timestamp:  time.Now().Add(-1 * time.Minute),
		Body:       "Hello world! 👍❤️",
		Type:       domain.MessageTypeText,
	}
	reactMsg := domain.Message{
		ID:           "react-1",
		ChatID:       "chat1@s.whatsapp.net",
		Sender:       "bob@s.whatsapp.net",
		SenderName:   "Bob",
		Timestamp:    time.Now(),
		Body:         "[Reaction: 🚀]",
		Type:         domain.MessageTypeReaction,
		QuotedID:     "msg-1",
		QuotedText:   "Hello world! 👍❤️",
		QuotedSender: "Alice 😀",
	}
	model.activeMsgs = []domain.Message{msg1, reactMsg}

	lines := model.renderChatView()
	rendered := strings.Join(lines, "\n")

	// Message body should have CLDR names
	if !strings.Contains(rendered, "Hello world! :thumbs up::red heart:") {
		t.Errorf("Expected emoji replaced in body, got:\n%s", rendered)
	}
	// Reaction should have CLDR name
	if !strings.Contains(rendered, "[Reaction: :rocket:]") {
		t.Errorf("Expected emoji replaced in reaction, got:\n%s", rendered)
	}
	// Sender name should have CLDR name
	if !strings.Contains(rendered, "Alice :grinning face:") {
		t.Errorf("Expected emoji replaced in sender name, got:\n%s", rendered)
	}

	// Switch back to icon mode
	model.cfg.DisplayEmoji = "icon"
	linesIcon := model.renderChatView()
	renderedIcon := strings.Join(linesIcon, "\n")
	if !strings.Contains(renderedIcon, "Hello world! 👍❤️") {
		t.Errorf("Expected original emoji in icon mode, got:\n%s", renderedIcon)
	}
	if !strings.Contains(renderedIcon, "[Reaction: 🚀]") {
		t.Errorf("Expected original reaction emoji in icon mode, got:\n%s", renderedIcon)
	}
}

func TestEmojiPickerIntegration(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.activeChatID = "chat1@s.whatsapp.net"
	model.activeName = "Alice"
	model.view = ViewChat
	model.width = 100
	model.height = 30

	// 1. Typing "!emoji" and pressing enter opens ViewEmojiPicker
	model.input.SetValue("!emoji")
	model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewEmojiPicker {
		t.Fatalf("Expected ViewEmojiPicker after enter on '!emoji', got %v", model.view)
	}

	// Verify render shows emoji and CLDR name
	lines := model.renderEmojiPickerView()
	rendered := strings.Join(lines, "\n")
	if !strings.Contains(rendered, "Select Emoji") {
		t.Errorf("Expected 'Select Emoji' header, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "thumbs up") {
		t.Errorf("Expected popular emoji 'thumbs up' in default view, got:\n%s", rendered)
	}

	// 2. Typing in search filters by CLDR name
	for _, r := range "rocket" {
		model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if len(model.filteredEmojis) == 0 || model.filteredEmojis[0].Emoji != "🚀" {
		t.Fatalf("Expected filteredEmojis[0] to be rocket 🚀, got %+v", model.filteredEmojis)
	}

	// 3. Navigation with ctrl+n and ctrl+p
	model.Update(tea.KeyMsg{Type: tea.KeyCtrlN})
	if len(model.filteredEmojis) > 1 && model.emojiCursor != 1 {
		t.Errorf("Expected emojiCursor to be 1 after ctrl+n, got %d", model.emojiCursor)
	}
	model.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if model.emojiCursor != 0 {
		t.Errorf("Expected emojiCursor to be 0 after ctrl+p, got %d", model.emojiCursor)
	}

	// 4. Pressing Enter inserts the emoji in place of "!emoji" in draft box and returns to ViewChat
	model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewChat {
		t.Fatalf("Expected ViewChat after selecting emoji, got %v", model.view)
	}
	if model.input.Value() != "🚀" {
		t.Errorf("Expected draft box to contain '🚀', got %q", model.input.Value())
	}

	// 5. Typing "!react" and pressing enter opens ViewEmojiPicker, pressing Esc returns with "!react" intact
	model.input.SetValue("!react")
	model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewEmojiPicker {
		t.Fatalf("Expected ViewEmojiPicker after enter on '!react', got %v", model.view)
	}
	model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if model.view != ViewChat {
		t.Fatalf("Expected ViewChat after Esc from emoji picker, got %v", model.view)
	}
	if model.input.Value() != "!react" {
		t.Errorf("Expected draft box to still contain '!react' after Esc, got %q", model.input.Value())
	}
	// Pressing enter now must treat text normally (sending it) without re-opening ViewEmojiPicker
	model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewChat {
		t.Fatalf("Expected ViewChat (normal message sending) after Enter on escaped '!react', got %v", model.view)
	}
	if model.input.Value() != "" {
		t.Errorf("Expected draft box to be cleared after sending normal text, got %q", model.input.Value())
	}

	// 6. Sentence replacement: "Great work !emoji cheers"
	model.input.SetValue("Great work !emoji cheers")
	model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewEmojiPicker {
		t.Fatalf("Expected ViewEmojiPicker, got %v", model.view)
	}
	// Select fire 🔥
	for _, r := range "fire" {
		model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if model.view != ViewChat {
		t.Fatalf("Expected ViewChat, got %v", model.view)
	}
	if model.input.Value() != "Great work 🔥 cheers" {
		t.Errorf("Expected draft box to contain 'Great work 🔥 cheers', got %q", model.input.Value())
	}
}

func TestReactToMessageFlow(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.activeChatID = "chat1@s.whatsapp.net"
	model.activeName = "Alice"
	model.view = ViewChat
	model.width = 100
	model.height = 30

	msg1 := domain.Message{
		ID:         "msg-1",
		ChatID:     "chat1@s.whatsapp.net",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Timestamp:  time.Now().Add(-1 * time.Minute),
		Body:       "Awesome project!",
		Type:       domain.MessageTypeText,
	}
	model.activeMsgs = []domain.Message{msg1}

	// 1. Enter hover mode on msg-1
	model.selectedMsgIdx = 0

	// 2. Press "Shift+R" to open reaction picker
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	if cmd == nil {
		t.Errorf("Expected blink command when opening reaction picker")
	}
	if model.view != ViewEmojiPicker {
		t.Fatalf("Expected ViewEmojiPicker after Shift+R, got %v", model.view)
	}
	if model.reactTargetMsg == nil || model.reactTargetMsg.ID != "msg-1" {
		t.Fatalf("Expected reactTargetMsg to be msg-1, got %+v", model.reactTargetMsg)
	}

	// Top option must be the cancel / remove option
	if len(model.filteredEmojis) == 0 || model.filteredEmojis[0].Name != "Remove reaction" {
		t.Fatalf("Expected top option to be 'Remove reaction', got %+v", model.filteredEmojis[0])
	}

	// Header should state 'React to Message'
	renderedLines := model.renderEmojiPickerView()
	rendered := strings.Join(renderedLines, "\n")
	if !strings.Contains(rendered, "React to Message") {
		t.Errorf("Expected 'React to Message' header, got:\n%s", rendered)
	}

	// 3. Pressing Esc cancels: does nothing, returns to ViewChat with hover mode disabled
	model.updateEmojiPicker(tea.KeyMsg{Type: tea.KeyEsc})
	if model.view != ViewChat {
		t.Fatalf("Expected ViewChat after Esc, got %v", model.view)
	}
	if model.reactTargetMsg != nil {
		t.Errorf("Expected reactTargetMsg to be cleared after Esc")
	}
	if model.selectedMsgIdx != -1 {
		t.Errorf("Expected selectedMsgIdx to be -1 (hover mode exited, bottom hints disabled), got %d", model.selectedMsgIdx)
	}
	if adapter.lastReactedID != "" {
		t.Errorf("Expected no reaction sent on Esc, got %q", adapter.lastReactedID)
	}

	// 4. Re-open reaction picker, filter to "fire", and press Enter to react 🔥
	model.selectedMsgIdx = 0
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	for _, r := range "fire" {
		model.updateEmojiPicker(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	reactCmd := model.updateEmojiPicker(tea.KeyMsg{Type: tea.KeyEnter})
	if reactCmd == nil {
		t.Fatalf("Expected reactCmd to be returned")
	}
	// Execute the returned cmd
	resMsg := reactCmd()
	model.Update(resMsg)

	if model.view != ViewChat {
		t.Fatalf("Expected ViewChat after reacting, got %v", model.view)
	}
	if adapter.lastReactedID != "msg-1" || adapter.lastReactedEmoji != "🔥" {
		t.Errorf("Expected adapter to receive reaction 🔥 on msg-1, got id=%q emoji=%q",
			adapter.lastReactedID, adapter.lastReactedEmoji)
	}
	if !strings.Contains(model.previewStatus, "Reacted 🔥") {
		t.Errorf("Expected previewStatus to show 'Reacted 🔥', got %q", model.previewStatus)
	}

	// Check that local activeMsgs has the reaction message
	hasReaction := false
	for _, m := range model.activeMsgs {
		if m.Type == domain.MessageTypeReaction && m.QuotedID == "msg-1" && strings.Contains(m.Body, "🔥") {
			hasReaction = true
			break
		}
	}
	if !hasReaction {
		t.Errorf("Expected local activeMsgs to reflect reaction 🔥, got %+v", model.activeMsgs)
	}

	// 5. Re-open reaction picker and select the top Cancel / Remove option (cursor 0)
	model.selectedMsgIdx = 0
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	if model.emojiCursor != 0 || model.filteredEmojis[0].Name != "Remove reaction" {
		t.Fatalf("Expected cursor 0 on 'Remove reaction', cursor=%d name=%q",
			model.emojiCursor, model.filteredEmojis[0].Name)
	}
	removeCmd := model.updateEmojiPicker(tea.KeyMsg{Type: tea.KeyEnter})
	if removeCmd == nil {
		t.Fatalf("Expected removeCmd to be returned")
	}
	resRemoveMsg := removeCmd()
	model.Update(resRemoveMsg)

	if adapter.lastReactedID != "msg-1" || adapter.lastReactedEmoji != "" {
		t.Errorf("Expected adapter to receive empty reaction on msg-1 for removal, got id=%q emoji=%q",
			adapter.lastReactedID, adapter.lastReactedEmoji)
	}
	if model.previewStatus != "Reaction removed" {
		t.Errorf("Expected previewStatus 'Reaction removed', got %q", model.previewStatus)
	}

	// Check that reaction message from user was removed in activeMsgs
	for _, m := range model.activeMsgs {
		if m.Type == domain.MessageTypeReaction && m.QuotedID == "msg-1" && m.IsFromMe {
			t.Errorf("Expected reaction to be removed from activeMsgs, but found %+v", m)
		}
	}
}

func TestClipboardPasteHandling(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.activeChatID = "123456@s.whatsapp.net"
	model.activeName = "Alice"
	model.view = ViewChat
	model.width = 80
	model.height = 24
	model.activeMsgs = []domain.Message{
		{ID: "m1", Body: "First message", Type: domain.MessageTypeText},
		{ID: "m2", Body: "Second message", Type: domain.MessageTypeText},
	}

	origFunc := readClipboardFunc
	defer func() { readClipboardFunc = origFunc }()

	// 1. Paste image via ctrl+v
	readClipboardFunc = func(ctx context.Context) (*ClipboardItem, error) {
		return &ClipboardItem{
			IsMedia:  true,
			FilePath: "/tmp/sample_screenshot.png",
			FileName: "sample_screenshot.png",
		}, nil
	}

	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlV})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd for ctrl+v")
	}
	msg := cmd()
	model.Update(msg)

	expectedPrefix := "file:///tmp/sample_screenshot.png "
	if model.input.Value() != expectedPrefix {
		t.Errorf("Expected input %q, got %q", expectedPrefix, model.input.Value())
	}
	if !strings.Contains(model.previewStatus, "Attached sample_screenshot.png") {
		t.Errorf("Expected previewStatus to indicate attachment, got %q", model.previewStatus)
	}

	// 2. Paste file when user already typed a caption
	model.input.SetValue("Please check this urgently!")
	readClipboardFunc = func(ctx context.Context) (*ClipboardItem, error) {
		return &ClipboardItem{
			IsMedia:  true,
			FilePath: "/home/user/invoice.pdf",
			FileName: "invoice.pdf",
		}, nil
	}

	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}, Alt: true})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd for alt+v")
	}
	msg = cmd()
	model.Update(msg)

	expectedWithCaption := "file:///home/user/invoice.pdf Please check this urgently!"
	if model.input.Value() != expectedWithCaption {
		t.Errorf("Expected input with preserved caption %q, got %q", expectedWithCaption, model.input.Value())
	}

	// 3. Paste file path containing spaces (should be quoted for parseFileURI)
	model.input.Reset()
	readClipboardFunc = func(ctx context.Context) (*ClipboardItem, error) {
		return &ClipboardItem{
			IsMedia:  true,
			FilePath: "/home/user/My Photos/vacation 2026.jpg",
			FileName: "vacation 2026.jpg",
		}, nil
	}
	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlV})
	msg = cmd()
	model.Update(msg)

	expectedQuoted := "file://\"/home/user/My Photos/vacation 2026.jpg\" "
	if model.input.Value() != expectedQuoted {
		t.Errorf("Expected quoted file URI %q, got %q", expectedQuoted, model.input.Value())
	}

	// 4. Paste plain text
	model.input.Reset()
	readClipboardFunc = func(ctx context.Context) (*ClipboardItem, error) {
		return &ClipboardItem{
			IsMedia: false,
			Text:    "Hello world from clipboard!",
		}, nil
	}
	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlV})
	msg = cmd()
	model.Update(msg)

	if model.input.Value() != "Hello world from clipboard!" {
		t.Errorf("Expected plain text in input, got %q", model.input.Value())
	}

	// 5. Paste while in message hover mode
	model.selectedMsgIdx = 1
	model.input.Blur()
	readClipboardFunc = func(ctx context.Context) (*ClipboardItem, error) {
		return &ClipboardItem{
			IsMedia:  true,
			FilePath: "/tmp/hover_paste.png",
			FileName: "hover_paste.png",
		}, nil
	}
	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlV})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd for ctrl+v in hover mode")
	}
	if model.selectedMsgIdx != -1 {
		t.Errorf("Expected hover mode to exit (selectedMsgIdx == -1), got %d", model.selectedMsgIdx)
	}
	msg = cmd()
	model.Update(msg)
	if !strings.HasPrefix(model.input.Value(), "file:///tmp/hover_paste.png") {
		t.Errorf("Expected attached file in input after hover paste, got %q", model.input.Value())
	}

	// 6. Paste with empty / error clipboard
	readClipboardFunc = func(ctx context.Context) (*ClipboardItem, error) {
		return nil, errors.New("clipboard empty")
	}
	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlV})
	msg = cmd()
	model.Update(msg)
	if !strings.Contains(model.previewStatus, "empty or unavailable") {
		t.Errorf("Expected previewStatus to indicate empty, got %q", model.previewStatus)
	}

	// 7. When clipboard_paste is disabled in config, ctrl+v/alt+v does not trigger clipboard reading
	disablePaste := false
	model.cfg.ClipboardPaste = &disablePaste
	called := false
	readClipboardFunc = func(ctx context.Context) (*ClipboardItem, error) {
		called = true
		return &ClipboardItem{IsMedia: true, FilePath: "/tmp/should_not_read.png"}, nil
	}
	model.previewStatus = "Normal"
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyCtrlV})
	if called {
		t.Errorf("Expected readClipboardFunc not to be called when clipboard_paste: false")
	}
	if model.previewStatus != "Normal" {
		t.Errorf("Expected previewStatus unchanged when clipboard_paste disabled, got %q", model.previewStatus)
	}
}

func TestClipboardPasteMultilineCRLF(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.activeChatID = "123456@s.whatsapp.net"
	model.activeName = "Alice"
	model.view = ViewChat
	model.width = 80
	model.height = 24
	model.input.Focus()

	origFunc := readClipboardFunc
	defer func() { readClipboardFunc = origFunc }()

	// 1. Alt+V with Windows CRLF multi-line text must not insert extra blank lines
	readClipboardFunc = func(ctx context.Context) (*ClipboardItem, error) {
		return &ClipboardItem{
			IsMedia: false,
			Text:    "Hello\r\nWorld",
		}, nil
	}
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}, Alt: true})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd for alt+v")
	}
	model.Update(cmd())

	if got := model.input.Value(); got != "Hello\nWorld" {
		t.Errorf("Expected %q without extra newline, got %q", "Hello\nWorld", got)
	}
	if lc := model.input.LineCount(); lc != 2 {
		t.Errorf("Expected LineCount 2, got %d", lc)
	}

	// 2. Intentional blank line in CRLF text is preserved as a single blank line
	model.input.Reset()
	readClipboardFunc = func(ctx context.Context) (*ClipboardItem, error) {
		return &ClipboardItem{
			IsMedia: false,
			Text:    "Line 1\r\n\r\nLine 3",
		}, nil
	}
	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}, Alt: true})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd for alt+v")
	}
	model.Update(cmd())

	if got := model.input.Value(); got != "Line 1\n\nLine 3" {
		t.Errorf("Expected %q, got %q", "Line 1\n\nLine 3", got)
	}
	if lc := model.input.LineCount(); lc != 3 {
		t.Errorf("Expected LineCount 3, got %d", lc)
	}

	// 3. Alt+V from message hover mode with CRLF text
	model.input.Reset()
	model.activeMsgs = []domain.Message{{ID: "m1", Body: "First", Type: domain.MessageTypeText}}
	model.selectedMsgIdx = 0
	model.input.Blur()
	readClipboardFunc = func(ctx context.Context) (*ClipboardItem, error) {
		return &ClipboardItem{
			IsMedia: false,
			Text:    "First\r\nSecond\r\nThird",
		}, nil
	}
	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}, Alt: true})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd for alt+v in hover mode")
	}
	model.Update(cmd())

	if got := model.input.Value(); got != "First\nSecond\nThird" {
		t.Errorf("Expected %q, got %q", "First\nSecond\nThird", got)
	}

	// 4. Bracketed paste KeyMsg with CRLF runes
	model.input.Reset()
	model.selectedMsgIdx = -1
	model.input.Focus()
	model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("Hello\r\nWorld"), Paste: true})
	if got := model.input.Value(); got != "Hello\nWorld" {
		t.Errorf("Expected bracketed paste %q without extra newline, got %q", "Hello\nWorld", got)
	}
}

func TestCleanupOnExitClearsClipboardCache(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// Create a dummy clipboard cache file
	pngData := []byte("\x89PNG\r\n\x1a\nexit-test-bytes")
	targetPath, err := saveClipboardImage(pngData)
	if err != nil {
		t.Fatalf("saveClipboardImage failed: %v", err)
	}

	if _, err := os.Stat(targetPath); err != nil {
		t.Fatalf("Expected file to exist before exit: %v", err)
	}

	// Exit TUI
	model.CleanupOnExit()

	// Verify file is cleared
	if _, err := os.Stat(targetPath); !os.IsNotExist(err) {
		t.Errorf("Expected file to be removed after CleanupOnExit, got err=%v", err)
	}
}

func TestCleanupOnExitCleansExpiredMedia(t *testing.T) {
	adapter := &mockAdapter{}
	expireHours := 48
	cfg := &config.Config{
		ExpireMedia: &expireHours,
	}
	model := NewModel(context.Background(), adapter, cfg)

	mediaDir, err := media.GetMediaCacheDir()
	if err != nil {
		t.Fatalf("Failed to get media cache dir: %v", err)
	}

	// 1. Create a fresh file (1 hour ago)
	freshFile := filepath.Join(mediaDir, "tui_exit_fresh.jpg")
	if err := os.WriteFile(freshFile, []byte("fresh media"), 0644); err != nil {
		t.Fatalf("Failed to write fresh file: %v", err)
	}
	defer os.Remove(freshFile)

	// 2. Create an expired file (50 hours ago > 48 hours)
	expiredFile := filepath.Join(mediaDir, "tui_exit_expired.jpg")
	if err := os.WriteFile(expiredFile, []byte("expired media"), 0644); err != nil {
		t.Fatalf("Failed to write expired file: %v", err)
	}
	defer os.Remove(expiredFile)

	oldTime := time.Now().Add(-50 * time.Hour)
	_ = os.Chtimes(expiredFile, oldTime, oldTime)

	// Exit TUI
	model.CleanupOnExit()

	// Verify expired file is cleaned, fresh file is preserved
	if _, err := os.Stat(expiredFile); !os.IsNotExist(err) {
		t.Errorf("Expected expired file %s to be deleted on CleanupOnExit", expiredFile)
	}
	if _, err := os.Stat(freshFile); err != nil {
		t.Errorf("Expected fresh file %s to be kept on CleanupOnExit, got err=%v", freshFile, err)
	}
}

func TestCleanupOnExitClearsMediaWhenClearOnExitEnabled(t *testing.T) {
	adapter := &mockAdapter{}
	clearOnExit := true
	cfg := &config.Config{
		ClearOnExit: &clearOnExit,
	}
	model := NewModel(context.Background(), adapter, cfg)

	mediaDir, err := media.GetMediaCacheDir()
	if err != nil {
		t.Fatalf("Failed to get media cache dir: %v", err)
	}

	freshFile := filepath.Join(mediaDir, "tui_exit_clear_all.jpg")
	if err := os.WriteFile(freshFile, []byte("fresh media that should be cleared"), 0644); err != nil {
		t.Fatalf("Failed to write fresh file: %v", err)
	}
	defer os.Remove(freshFile)

	// Exit TUI
	model.CleanupOnExit()

	// Verify fresh file is cleared because clear_on_exit is true
	if _, err := os.Stat(freshFile); !os.IsNotExist(err) {
		t.Errorf("Expected media file %s to be deleted on CleanupOnExit when clear_on_exit is true", freshFile)
	}
}

func TestArchivedChatWithMentionDisplayedInUnreadSection(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 100
	model.height = 30

	// Mock adapter: both chats are archived in WhatsApp
	adapter.archivedChats = map[string]bool{
		"archived_group@g.us":          true,
		"archived_user@s.whatsapp.net": true,
	}

	// 1. Incoming message in archived group WITHOUT mention
	model.handleIncomingMessage(domain.Message{
		ID:         "m_no_mention",
		ChatID:     "archived_group@g.us",
		ChatName:   "Archived Work Group",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "Just some general chat message",
		Timestamp:  time.Now(),
	})

	// When showArchived is false, it should NOT be in active chatOrder
	if len(model.chatOrder) != 0 {
		t.Fatalf("Expected 0 chats in active unread list for archived group without mention, got %d", len(model.chatOrder))
	}

	// 2. Incoming message in archived group WITH mention (@You)
	model.handleIncomingMessage(domain.Message{
		ID:         "m_with_mention",
		ChatID:     "archived_group@g.us",
		ChatName:   "Archived Work Group",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "Hey @You need your urgent review here",
		Timestamp:  time.Now().Add(time.Second),
	})

	// Now it MUST be displayed in active unread section (!m.showArchived)
	if len(model.chatOrder) != 1 || model.chatOrder[0] != "archived_group@g.us" {
		t.Fatalf("Expected archived group with mention to be displayed in unread section, got %v", model.chatOrder)
	}

	// Check rendering contains [Archived] and mention indicator
	rendered := strings.Join(model.renderUnreadListView(), "\n")
	if !strings.Contains(rendered, "[Archived]") {
		t.Errorf("Expected '[Archived]' in rendered view for archived chat displayed in unread section, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "@") {
		t.Errorf("Expected '@' mention badge in rendered unread view, got:\n%s", rendered)
	}

	// 3. Incoming message in archived 1-on-1 chat WITH mention
	model.handleIncomingMessage(domain.Message{
		ID:          "m_dm_mention",
		ChatID:      "archived_user@s.whatsapp.net",
		ChatName:    "Old Friend",
		Sender:      "archived_user@s.whatsapp.net",
		SenderName:  "Old Friend",
		Body:        "Hey @You are you still around?",
		IsMentioned: true,
		Timestamp:   time.Now().Add(2 * time.Second),
	})

	// Now both chats should be in active unread section
	if len(model.chatOrder) != 2 {
		t.Fatalf("Expected 2 chats in active unread section, got %d (%v)", len(model.chatOrder), model.chatOrder)
	}

	// 4. Opening the chat clears HasMention
	model.cursor = 0
	_ = model.updateUnreadList(tea.KeyMsg{Type: tea.KeyEnter})
	openedID := model.activeChatID
	if model.unreadChats[openedID].HasMention {
		t.Errorf("Expected HasMention to be cleared after opening chat %s", openedID)
	}
}

func TestUnreadListNavigationKeybinds(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 80
	model.height = 24
	model.view = ViewUnreadList

	chats := []string{"chat1@s.whatsapp.net", "chat2@s.whatsapp.net", "chat3@s.whatsapp.net", "chat4@s.whatsapp.net"}
	for _, id := range chats {
		model.unreadChats[id] = &UnreadChat{
			ChatID: id,
			Name:   id,
			Messages: []domain.Message{
				{ID: "m_" + id, ChatID: id, Sender: id, Body: "Hello from " + id, Timestamp: time.Now()},
			},
		}
	}
	model.chatOrder = chats
	model.cursor = 0

	// 1. Test Ctrl+N moves down
	model.updateUnreadList(tea.KeyMsg{Type: tea.KeyCtrlN})
	if model.cursor != 1 {
		t.Errorf("Expected cursor=1 after Ctrl+N, got %d", model.cursor)
	}
	model.updateUnreadList(tea.KeyMsg{Type: tea.KeyCtrlN})
	if model.cursor != 2 {
		t.Errorf("Expected cursor=2 after second Ctrl+N, got %d", model.cursor)
	}

	// 2. Test Ctrl+P moves up
	model.updateUnreadList(tea.KeyMsg{Type: tea.KeyCtrlP})
	if model.cursor != 1 {
		t.Errorf("Expected cursor=1 after Ctrl+P, got %d", model.cursor)
	}

	// 3. Test 'G' jumps to bottom (index 3)
	model.updateUnreadList(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
	if model.cursor != 3 {
		t.Errorf("Expected cursor=3 after 'G', got %d", model.cursor)
	}

	// 4. Test 'g' jumps to top (index 0)
	model.updateUnreadList(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	if model.cursor != 0 {
		t.Errorf("Expected cursor=0 after 'g', got %d", model.cursor)
	}

	// 5. Test 'End' jumps to bottom
	model.updateUnreadList(tea.KeyMsg{Type: tea.KeyEnd})
	if model.cursor != 3 {
		t.Errorf("Expected cursor=3 after 'End', got %d", model.cursor)
	}

	// 6. Test 'Home' jumps to top
	model.updateUnreadList(tea.KeyMsg{Type: tea.KeyHome})
	if model.cursor != 0 {
		t.Errorf("Expected cursor=0 after 'Home', got %d", model.cursor)
	}

	// 7. Test 'l' opens selected chat
	model.cursor = 1
	openCmd := model.updateUnreadList(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	if model.view != ViewChat {
		t.Errorf("Expected ViewChat after 'l', got %v", model.view)
	}
	if model.activeChatID != "chat2@s.whatsapp.net" {
		t.Errorf("Expected activeChatID chat2 after 'l', got %s", model.activeChatID)
	}
	if openCmd == nil {
		t.Errorf("Expected non-nil openCmd after 'l'")
	}

	// 8. Return to inbox and test 'Right' arrow opens chat
	model.view = ViewUnreadList
	model.cursor = 2
	rightCmd := model.updateUnreadList(tea.KeyMsg{Type: tea.KeyRight})
	if model.view != ViewChat {
		t.Errorf("Expected ViewChat after 'Right', got %v", model.view)
	}
	if model.activeChatID != "chat3@s.whatsapp.net" {
		t.Errorf("Expected activeChatID chat3 after 'Right', got %s", model.activeChatID)
	}
	if rightCmd == nil {
		t.Errorf("Expected non-nil rightCmd after 'Right'")
	}
}

func TestChatMessageTimestampFormat(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 100
	model.height = 30
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"
	model.activeName = "Alice"

	// Create messages with specific dates
	ts1 := time.Date(2025, time.February, 9, 14, 5, 0, 0, time.Local)
	ts2 := time.Date(2026, time.October, 4, 9, 45, 0, 0, time.Local)
	ts3 := time.Date(2026, time.October, 4, 10, 0, 0, 0, time.Local)

	model.activeMsgs = []domain.Message{
		{
			ID:         "msg1",
			ChatID:     model.activeChatID,
			Sender:     model.activeChatID,
			SenderName: "Alice",
			Timestamp:  ts1,
			Body:       "Old message from earlier date",
		},
		{
			ID:        "msg2",
			ChatID:    model.activeChatID,
			IsFromMe:  true,
			Timestamp: ts2,
			Body:      "Recent response",
		},
		{
			ID:         "msg3",
			ChatID:     model.activeChatID,
			Sender:     model.activeChatID,
			SenderName: "Alice",
			Timestamp:  ts3,
			Body:       "Followup on same day",
		},
	}

	viewOutput := strings.Join(model.renderChatView(), "\n")

	// 1. Verify date divider line breaks with DD/MM/YYYY
	if !strings.Contains(viewOutput, "09/02/2025") {
		t.Errorf("renderChatView() expected to contain date divider with '09/02/2025', but output was:\n%s", viewOutput)
	}
	if !strings.Contains(viewOutput, "04/10/2026") {
		t.Errorf("renderChatView() expected to contain date divider with '04/10/2026', but output was:\n%s", viewOutput)
	}
	// Verify date divider has divider rules
	if !strings.Contains(viewOutput, "─") {
		t.Errorf("renderChatView() expected to contain divider rule '─', but output was:\n%s", viewOutput)
	}

	// 2. Verify date for 04/10/2026 appears only once even with 2 messages on that day
	if strings.Count(viewOutput, "04/10/2026") != 1 {
		t.Errorf("Expected date '04/10/2026' to appear exactly once for the day, appeared %d times", strings.Count(viewOutput, "04/10/2026"))
	}

	// 3. Verify message headers beside sender have compact HH:MM
	if !strings.Contains(viewOutput, "14:05") {
		t.Errorf("renderChatView() expected to contain sender time '14:05', but output was:\n%s", viewOutput)
	}
	if !strings.Contains(viewOutput, "09:45") {
		t.Errorf("renderChatView() expected to contain sender time '09:45', but output was:\n%s", viewOutput)
	}
	if !strings.Contains(viewOutput, "10:00") {
		t.Errorf("renderChatView() expected to contain sender time '10:00', but output was:\n%s", viewOutput)
	}
}

func TestReplyWithFileAttachment(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 100
	model.height = 30
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"
	model.activeName = "Alice"

	// 1. Initial message to reply to
	targetMsg := domain.Message{
		ID:         "target-msg-789",
		ChatID:     model.activeChatID,
		Sender:     model.activeChatID,
		SenderName: "Alice",
		Timestamp:  time.Now(),
		Body:       "Please find attached report",
	}
	model.activeMsgs = []domain.Message{targetMsg}

	// 2. Set reply target (e.g. by pressing 'r' while hovering)
	model.replyToMsg = &model.activeMsgs[0]

	// 3. Attach file via file:// URI (e.g. from file picker or clipboard paste)
	filePath := "/tmp/mock_report.pdf"
	model.input.SetValue("file://" + filePath + " Here is my review")

	// 4. Press Enter to send
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd on Enter")
	}

	// 5. Verify replyToMsg is cleared from model state after initiating send
	if model.replyToMsg != nil {
		t.Errorf("Expected model.replyToMsg to be cleared after sending, got %+v", model.replyToMsg)
	}

	// 6. Execute send command
	sentResult := cmd()
	sentMsg, ok := sentResult.(messageSentMsg)
	if !ok {
		t.Fatalf("Expected messageSentMsg result, got %T", sentResult)
	}

	// 7. Verify adapter received quoting information
	if adapter.lastQuotedID != "target-msg-789" {
		t.Errorf("Expected adapter.lastQuotedID to be 'target-msg-789', got %q", adapter.lastQuotedID)
	}
	if sentMsg.QuotedID != "target-msg-789" {
		t.Errorf("Expected sentMsg.QuotedID to be 'target-msg-789', got %q", sentMsg.QuotedID)
	}
	if sentMsg.QuotedText != "Please find attached report" {
		t.Errorf("Expected sentMsg.QuotedText to be 'Please find attached report', got %q", sentMsg.QuotedText)
	}
	if sentMsg.QuotedSender != model.activeChatID {
		t.Errorf("Expected sentMsg.QuotedSender to be %q, got %q", model.activeChatID, sentMsg.QuotedSender)
	}

	// 8. Update model with sent message and verify it renders quoted preview in chat view
	model.Update(sentMsg)
	if len(model.activeMsgs) != 2 {
		t.Fatalf("Expected 2 active messages, got %d", len(model.activeMsgs))
	}
	chatView := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(chatView, "Please find attached report") {
		t.Errorf("Expected chatView to render quoted text preview 'Please find attached report', got:\n%s", chatView)
	}
}

func TestDeleteMessageForMe(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "123456789@s.whatsapp.net"

	m1 := domain.Message{ID: "msg-1", ChatID: model.activeChatID, Body: "First message", Timestamp: time.Now()}
	m2 := domain.Message{ID: "msg-2", ChatID: model.activeChatID, Body: "Second message to delete", Timestamp: time.Now()}
	m3 := domain.Message{ID: "msg-3", ChatID: model.activeChatID, Body: "Third message", Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1, m2, m3}

	model.unreadChats[model.activeChatID] = &UnreadChat{
		ChatID:   model.activeChatID,
		Messages: []domain.Message{m1, m2, m3},
	}

	// Hover over second message (idx 1)
	model.selectedMsgIdx = 1

	// 1. Press 'd' to initiate delete for me -> triggers y/N confirmation prompt
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if cmd != nil {
		t.Fatalf("Expected nil command while awaiting y/N confirmation, got %v", cmd)
	}
	if !model.confirmDelete {
		t.Fatalf("Expected confirmDelete to be true after pressing 'd'")
	}
	if model.pendingDeleteForEveryone {
		t.Errorf("Expected pendingDeleteForEveryone to be false for 'd'")
	}
	chatView := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(chatView, "Delete message for you? (y/N)") {
		t.Errorf("Expected chatView to render 'Delete message for you? (y/N)', got:\n%s", chatView)
	}

	// 2. Press 'y' to confirm deletion
	confirmCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if confirmCmd == nil {
		t.Fatalf("Expected non-nil command after confirming with 'y'")
	}
	if model.confirmDelete {
		t.Errorf("Expected confirmDelete to be false after confirmation")
	}

	// Message should be removed locally immediately
	if len(model.activeMsgs) != 2 {
		t.Fatalf("Expected 2 active messages after deletion, got %d", len(model.activeMsgs))
	}
	if model.activeMsgs[0].ID != "msg-1" || model.activeMsgs[1].ID != "msg-3" {
		t.Errorf("Unexpected active messages remaining: %+v", model.activeMsgs)
	}
	unreadMsgs := model.unreadChats[model.activeChatID].Messages
	if len(unreadMsgs) != 2 || unreadMsgs[0].ID != "msg-1" || unreadMsgs[1].ID != "msg-3" {
		t.Errorf("Unexpected unread chat messages remaining: %+v", unreadMsgs)
	}

	// Execute deletion command
	res := confirmCmd()
	delMsg, ok := res.(messageDeletedMsg)
	if !ok {
		t.Fatalf("Expected messageDeletedMsg result, got %T", res)
	}
	if delMsg.DeleteForEveryone {
		t.Errorf("Expected DeleteForEveryone to be false for 'd'")
	}
	if adapter.lastDeletedID != "msg-2" {
		t.Errorf("Expected adapter.lastDeletedID to be 'msg-2', got %q", adapter.lastDeletedID)
	}
	if adapter.lastDeleteForEveryone {
		t.Errorf("Expected adapter.lastDeleteForEveryone to be false")
	}

	// Pass message to Update
	model.Update(delMsg)
	if model.previewStatus != "Deleted message for you" {
		t.Errorf("Expected previewStatus 'Deleted message for you', got %q", model.previewStatus)
	}
}

func TestDeleteMessageForEveryone_OwnMessage(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "123456789@s.whatsapp.net"

	m1 := domain.Message{ID: "msg-own", ChatID: model.activeChatID, Body: "My message", IsFromMe: true, Timestamp: time.Now()}
	m2 := domain.Message{ID: "msg-other", ChatID: model.activeChatID, Body: "Their message", IsFromMe: false, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1, m2}

	// Hover over own message
	model.selectedMsgIdx = 0

	// 1. Press 'D' (Shift+D) -> triggers y/N confirmation prompt
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
	if cmd != nil {
		t.Fatalf("Expected nil cmd awaiting confirmation for Shift+D on own message")
	}
	if !model.confirmDelete {
		t.Fatalf("Expected confirmDelete to be true after pressing 'D'")
	}
	if !model.pendingDeleteForEveryone {
		t.Errorf("Expected pendingDeleteForEveryone to be true for 'D'")
	}
	chatView := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(chatView, "Delete message for everyone? (y/N)") {
		t.Errorf("Expected chatView to render 'Delete message for everyone? (y/N)', got:\n%s", chatView)
	}

	// 2. Press 'y' to confirm
	confirmCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if confirmCmd == nil {
		t.Fatalf("Expected non-nil cmd after confirming 'y'")
	}

	if len(model.activeMsgs) != 2 || !model.activeMsgs[0].IsRevoke {
		t.Errorf("Expected own message to remain in activeMsgs with IsRevoke=true, got: %+v", model.activeMsgs)
	}
	rendered := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(rendered, "[Deleted for everyone]") {
		t.Errorf("Expected rendered view to contain '[Deleted for everyone]', got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "My message") {
		t.Errorf("Expected rendered view to contain 'My message', got:\n%s", rendered)
	}

	res := confirmCmd()
	delMsg, ok := res.(messageDeletedMsg)
	if !ok {
		t.Fatalf("Expected messageDeletedMsg result, got %T", res)
	}
	if !delMsg.DeleteForEveryone {
		t.Errorf("Expected DeleteForEveryone to be true for 'D'")
	}
	if adapter.lastDeletedID != "msg-own" {
		t.Errorf("Expected adapter.lastDeletedID to be 'msg-own', got %q", adapter.lastDeletedID)
	}
	if !adapter.lastDeleteForEveryone {
		t.Errorf("Expected adapter.lastDeleteForEveryone to be true")
	}

	model.Update(delMsg)
	if model.previewStatus != "Deleted message for everyone" {
		t.Errorf("Expected previewStatus 'Deleted message for everyone', got %q", model.previewStatus)
	}
}

func TestDeleteMessageForEveryone_GroupAdmin(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "123456789@g.us" // Group chat

	m1 := domain.Message{ID: "msg-member", ChatID: model.activeChatID, Sender: "member@s.whatsapp.net", Body: "Member message", IsFromMe: false, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1}

	// Hover over message in group
	model.selectedMsgIdx = 0

	// 1. Press Shift+d (emits rune 'D') -> prompts confirmation
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
	if cmd != nil {
		t.Fatalf("Expected nil cmd awaiting confirmation in group chat")
	}
	if !model.confirmDelete || !model.pendingDeleteForEveryone {
		t.Fatalf("Expected confirmDelete=true, pendingDeleteForEveryone=true")
	}

	// 2. Press 'Y' to confirm
	confirmCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'Y'}})
	if confirmCmd == nil {
		t.Fatalf("Expected non-nil cmd after confirming 'Y' in group chat")
	}

	if len(model.activeMsgs) != 1 || !model.activeMsgs[0].IsRevoke {
		t.Errorf("Expected group message to remain in activeMsgs with IsRevoke=true, got: %+v", model.activeMsgs)
	}

	res := confirmCmd()
	delMsg, ok := res.(messageDeletedMsg)
	if !ok {
		t.Fatalf("Expected messageDeletedMsg result, got %T", res)
	}
	if !delMsg.DeleteForEveryone {
		t.Errorf("Expected DeleteForEveryone to be true for Shift+d in group chat")
	}
	if adapter.lastDeletedID != "msg-member" {
		t.Errorf("Expected adapter.lastDeletedID to be 'msg-member', got %q", adapter.lastDeletedID)
	}
	if !adapter.lastDeleteForEveryone {
		t.Errorf("Expected adapter.lastDeleteForEveryone to be true")
	}
}

func TestDeleteMessageForEveryone_DirectChatBlocked(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net" // 1-on-1 direct chat

	m1 := domain.Message{ID: "msg-friend", ChatID: model.activeChatID, Body: "Friend's message", IsFromMe: false, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1}

	// Hover over someone else's message in 1-on-1 chat
	model.selectedMsgIdx = 0

	// Press 'D' (Shift+D)
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
	if cmd != nil {
		t.Fatalf("Expected nil cmd when trying to delete someone else's message for everyone in direct chat")
	}

	// Message should NOT be removed and confirmDelete should NOT be set
	if model.confirmDelete {
		t.Errorf("Expected confirmDelete to be false when delete for all is not permitted")
	}
	if len(model.activeMsgs) != 1 {
		t.Errorf("Expected message to remain in activeMsgs, got %d", len(model.activeMsgs))
	}

	// Status notice explaining why
	if !strings.Contains(model.previewStatus, "Cannot delete for all") {
		t.Errorf("Expected warning status 'Cannot delete for all...', got %q", model.previewStatus)
	}
	if adapter.lastDeletedID != "" {
		t.Errorf("Expected no deletion performed on adapter, got %q", adapter.lastDeletedID)
	}
}

func TestDeleteMessage_Cancel(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "123456789@s.whatsapp.net"

	m1 := domain.Message{ID: "msg-1", ChatID: model.activeChatID, Body: "First message", Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1}
	model.selectedMsgIdx = 0

	// 1. Press 'd' -> prompts
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if !model.confirmDelete {
		t.Fatalf("Expected confirmDelete to be true")
	}

	// 2. Press 'n' -> cancels
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if cmd != nil {
		t.Errorf("Expected nil command on cancel")
	}
	if model.confirmDelete {
		t.Errorf("Expected confirmDelete to be false after cancel")
	}
	if len(model.activeMsgs) != 1 {
		t.Errorf("Expected message to remain in activeMsgs after cancel")
	}
	if model.previewStatus != "Deletion cancelled" {
		t.Errorf("Expected previewStatus 'Deletion cancelled', got %q", model.previewStatus)
	}
	if adapter.lastDeletedID != "" {
		t.Errorf("Expected no adapter deletion, got %q", adapter.lastDeletedID)
	}

	// 3. Test cancel with 'esc'
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if !model.confirmDelete {
		t.Fatalf("Expected confirmDelete to be true")
	}
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyEsc})
	if model.confirmDelete {
		t.Errorf("Expected confirmDelete to be false after Esc")
	}
	if model.previewStatus != "Deletion cancelled" {
		t.Errorf("Expected previewStatus 'Deletion cancelled', got %q", model.previewStatus)
	}
}

func TestEditMessage_Success(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"

	m1 := domain.Message{ID: "msg-edit-1", ChatID: model.activeChatID, Body: "Original message text", IsFromMe: true, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1}

	// 1. Hover over sent message
	model.selectedMsgIdx = 0

	// 2. Press 'e' to edit message
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd (textinput.Blink) when pressing 'e'")
	}
	if model.selectedMsgIdx != -1 {
		t.Errorf("Expected hover mode to exit, got %d", model.selectedMsgIdx)
	}
	if !model.input.Focused() {
		t.Errorf("Expected input to be focused")
	}
	if model.input.Value() != "Original message text" {
		t.Errorf("Expected input to have message text, got %q", model.input.Value())
	}
	if model.editTargetMsg == nil || model.editTargetMsg.ID != "msg-edit-1" {
		t.Fatalf("Expected editTargetMsg to be msg-edit-1, got %+v", model.editTargetMsg)
	}

	// Verify edit bar rendered in chat view
	chatView := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(chatView, "Editing: ") {
		t.Errorf("Expected chatView to render 'Editing: ' bar, got:\n%s", chatView)
	}

	// 3. Edit input value and press Enter
	model.input.SetValue("Updated message text")
	saveCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if saveCmd == nil {
		t.Fatalf("Expected non-nil saveCmd on Enter")
	}
	if model.editTargetMsg != nil {
		t.Errorf("Expected editTargetMsg to be cleared after initiating save")
	}
	if model.previewStatus != "Editing message..." {
		t.Errorf("Expected previewStatus 'Editing message...', got %q", model.previewStatus)
	}

	// 4. Execute edit command and update model
	res := saveCmd()
	editMsg, ok := res.(messageEditedMsg)
	if !ok {
		t.Fatalf("Expected messageEditedMsg result, got %T", res)
	}
	if adapter.lastEditedID != "msg-edit-1" {
		t.Errorf("Expected adapter.lastEditedID to be 'msg-edit-1', got %q", adapter.lastEditedID)
	}
	if adapter.lastEditedText != "Updated message text" {
		t.Errorf("Expected adapter.lastEditedText to be 'Updated message text', got %q", adapter.lastEditedText)
	}

	model.Update(editMsg)
	if model.activeMsgs[0].Body != "Updated message text" {
		t.Errorf("Expected activeMsgs[0].Body to be updated to 'Updated message text', got %q", model.activeMsgs[0].Body)
	}
	if model.previewStatus != "Message edited" {
		t.Errorf("Expected previewStatus 'Message edited', got %q", model.previewStatus)
	}
}

func TestEditMessage_BlockedOthersMessage(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"

	m1 := domain.Message{ID: "msg-other", ChatID: model.activeChatID, Body: "Someone else's message", IsFromMe: false, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1}

	// Hover over someone else's message
	model.selectedMsgIdx = 0

	// Press 'e'
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if cmd != nil {
		t.Errorf("Expected nil command when trying to edit someone else's message")
	}
	if model.editTargetMsg != nil {
		t.Errorf("Expected editTargetMsg to remain nil")
	}
	if !strings.Contains(model.previewStatus, "only your own sent messages can be edited") {
		t.Errorf("Expected warning status about editing others' messages, got %q", model.previewStatus)
	}
	if model.selectedMsgIdx != 0 {
		t.Errorf("Expected to stay in hover mode")
	}
}

func TestEditMessage_Cancel(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"

	m1 := domain.Message{ID: "msg-1", ChatID: model.activeChatID, Body: "Draft message", IsFromMe: true, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1}

	// 1. Enter edit mode
	model.selectedMsgIdx = 0
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if model.editTargetMsg == nil {
		t.Fatalf("Expected editTargetMsg to be set")
	}

	// 2. Press Esc to cancel
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyEsc})
	if model.editTargetMsg != nil {
		t.Errorf("Expected editTargetMsg to be nil after Esc")
	}
	if model.input.Value() != "" {
		t.Errorf("Expected input to be cleared after Esc, got %q", model.input.Value())
	}
	if model.previewStatus != "Edit cancelled" {
		t.Errorf("Expected previewStatus 'Edit cancelled', got %q", model.previewStatus)
	}
}

func TestEditMessage_Unchanged(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"

	m1 := domain.Message{ID: "msg-1", ChatID: model.activeChatID, Body: "No changes needed", IsFromMe: true, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1}

	// 1. Enter edit mode
	model.selectedMsgIdx = 0
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})

	// 2. Press Enter without changing text
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Errorf("Expected nil command when text is unchanged")
	}
	if model.editTargetMsg != nil {
		t.Errorf("Expected editTargetMsg to be cleared")
	}
	if model.previewStatus != "Message unchanged" {
		t.Errorf("Expected previewStatus 'Message unchanged', got %q", model.previewStatus)
	}
	if adapter.lastEditedID != "" {
		t.Errorf("Expected no edit called on adapter")
	}
}

func TestEditMessage_BlockedMediaMessage(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"

	testCases := []struct {
		name string
		msg  domain.Message
	}{
		{
			name: "Image message",
			msg:  domain.Message{ID: "msg-img", ChatID: model.activeChatID, Body: "[Image]", Type: domain.MessageTypeImage, IsFromMe: true, Timestamp: time.Now()},
		},
		{
			name: "Document message",
			msg:  domain.Message{ID: "msg-doc", ChatID: model.activeChatID, Body: "[Document: invoice.pdf]", Type: domain.MessageTypeDocument, IsFromMe: true, Timestamp: time.Now()},
		},
		{
			name: "Video message",
			msg:  domain.Message{ID: "msg-vid", ChatID: model.activeChatID, Body: "[Video]", Type: domain.MessageTypeVideo, IsFromMe: true, Timestamp: time.Now()},
		},
		{
			name: "Text body with document placeholder",
			msg:  domain.Message{ID: "msg-doc-txt", ChatID: model.activeChatID, Body: "[Document: report.docx]", Type: domain.MessageTypeText, IsFromMe: true, Timestamp: time.Now()},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			model.activeMsgs = []domain.Message{tc.msg}
			model.selectedMsgIdx = 0
			model.editTargetMsg = nil
			model.previewStatus = ""

			cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
			if cmd != nil {
				t.Errorf("Expected nil command when pressing 'e' on media/attachment message")
			}
			if model.editTargetMsg != nil {
				t.Errorf("Expected editTargetMsg to remain nil")
			}
			if model.previewStatus != "Cannot edit media or attachment messages" {
				t.Errorf("Expected 'Cannot edit media or attachment messages', got %q", model.previewStatus)
			}
			if model.selectedMsgIdx != 0 {
				t.Errorf("Expected to remain in hover mode")
			}
		})
	}
}

func TestEditMessage_BlockedFileAttachment(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"

	m1 := domain.Message{ID: "msg-edit-txt", ChatID: model.activeChatID, Body: "Original draft", IsFromMe: true, Type: domain.MessageTypeText, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1}

	// 1. Enter edit mode
	model.selectedMsgIdx = 0
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if model.editTargetMsg == nil {
		t.Fatalf("Expected editTargetMsg to be set")
	}

	// 2. Alt+F should be blocked
	altFCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}, Alt: true})
	if altFCmd != nil {
		t.Errorf("Expected nil command for alt+f during edit")
	}
	if model.previewStatus != "Cannot attach files while editing a message" {
		t.Errorf("Expected 'Cannot attach files while editing a message', got %q", model.previewStatus)
	}
	if model.editTargetMsg == nil {
		t.Errorf("Expected editTargetMsg to remain active")
	}

	// 3. filePickedMsg should be blocked
	_, _ = model.Update(filePickedMsg{Path: "/tmp/sample.png"})
	if model.previewStatus != "Cannot attach files while editing a message" {
		t.Errorf("Expected 'Cannot attach files while editing a message', got %q", model.previewStatus)
	}
	if strings.Contains(model.input.Value(), "file://") {
		t.Errorf("Expected input to not contain file URI, got %q", model.input.Value())
	}
	if model.editTargetMsg == nil {
		t.Errorf("Expected editTargetMsg to remain active")
	}

	// 4. clipboardPasteMsg with media should be blocked
	_, _ = model.Update(clipboardPasteMsg{
		Item: &ClipboardItem{
			IsMedia:  true,
			FilePath: "/tmp/clipboard.png",
		},
	})
	if model.previewStatus != "Cannot attach files while editing a message" {
		t.Errorf("Expected 'Cannot attach files while editing a message', got %q", model.previewStatus)
	}
	if strings.Contains(model.input.Value(), "file://") {
		t.Errorf("Expected input to not contain file URI, got %q", model.input.Value())
	}
	if model.editTargetMsg == nil {
		t.Errorf("Expected editTargetMsg to remain active")
	}

	// 5. clipboardPasteMsg with text should NOT be blocked
	_, _ = model.Update(clipboardPasteMsg{
		Item: &ClipboardItem{
			IsMedia: false,
			Text:    " plus text",
		},
	})
	if !strings.Contains(model.input.Value(), "plus text") {
		t.Errorf("Expected text paste to be accepted, input is %q", model.input.Value())
	}

	// 6. Enter with file:// URI should be blocked
	model.input.SetValue("file:///tmp/attached_file.pdf")
	enterCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if enterCmd != nil {
		t.Errorf("Expected nil command on Enter with file:// URI during edit")
	}
	if model.previewStatus != "Cannot attach files while editing a message" {
		t.Errorf("Expected 'Cannot attach files while editing a message', got %q", model.previewStatus)
	}
	if model.editTargetMsg == nil {
		t.Errorf("Expected editTargetMsg to remain active after blocked Enter")
	}
	if model.input.Value() != "file:///tmp/attached_file.pdf" {
		t.Errorf("Expected input to be preserved for user correction, got %q", model.input.Value())
	}
}

func TestMultiSelect_ToggleAndAdvance(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"

	m1 := domain.Message{ID: "m1", ChatID: model.activeChatID, Body: "First message", IsFromMe: true, Timestamp: time.Now()}
	m2 := domain.Message{ID: "m2", ChatID: model.activeChatID, Body: "Second message", IsFromMe: false, Timestamp: time.Now()}
	m3 := domain.Message{ID: "m3", ChatID: model.activeChatID, Body: "Third message", IsFromMe: true, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1, m2, m3}

	// 1. Enter hover mode at index 0
	model.selectedMsgIdx = 0

	// 2. Press Space: selects m1, advances to index 1
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeySpace})
	if !model.isMsgMultiSelected("m1") {
		t.Errorf("Expected m1 to be selected")
	}
	if model.selectedMsgIdx != 1 {
		t.Errorf("Expected selectedMsgIdx to be 1, got %d", model.selectedMsgIdx)
	}

	// 3. Press Space: selects m2, advances to index 2
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeySpace})
	if !model.isMsgMultiSelected("m2") {
		t.Errorf("Expected m2 to be selected")
	}
	if model.selectedMsgIdx != 2 {
		t.Errorf("Expected selectedMsgIdx to be 2, got %d", model.selectedMsgIdx)
	}
	if len(model.multiSelectedMsgs) != 2 {
		t.Errorf("Expected 2 messages selected, got %d", len(model.multiSelectedMsgs))
	}

	// 4. Move up to index 1 and toggle off
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if model.selectedMsgIdx != 1 {
		t.Errorf("Expected selectedMsgIdx to be 1 after 'k', got %d", model.selectedMsgIdx)
	}
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeySpace})
	if model.isMsgMultiSelected("m2") {
		t.Errorf("Expected m2 to be toggled off")
	}
	if !model.isMsgMultiSelected("m1") {
		t.Errorf("Expected m1 to still be selected")
	}

	// 5. Press Esc: should clear selection while remaining in hover mode
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyPgUp})
	offset := model.chatScrollOffset
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyEsc})
	if len(model.multiSelectedMsgs) != 0 {
		t.Errorf("Expected selection to be cleared on Esc, got %d", len(model.multiSelectedMsgs))
	}
	if model.selectedMsgIdx < 0 {
		t.Errorf("Expected to remain in hover mode on first Esc")
	}
	if model.chatScrollOffset != offset {
		t.Errorf("Expected first Esc to keep scroll offset %d, got %d", offset, model.chatScrollOffset)
	}

	// 6. Press Esc again: returns to input mode
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyEsc})
	if model.selectedMsgIdx != -1 {
		t.Errorf("Expected to exit hover mode on second Esc, got %d", model.selectedMsgIdx)
	}
	if model.chatScrollOffset != 0 {
		t.Errorf("Expected second Esc to scroll to the latest message, got offset %d", model.chatScrollOffset)
	}
}

func TestMultiSelect_CopyTextOnly(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"

	m1 := domain.Message{ID: "m1", ChatID: model.activeChatID, Body: "Alpha text", Type: domain.MessageTypeText, Timestamp: time.Now()}
	m2 := domain.Message{ID: "m2", ChatID: model.activeChatID, Body: "[Image]", Type: domain.MessageTypeImage, Timestamp: time.Now()}
	m3 := domain.Message{ID: "m3", ChatID: model.activeChatID, Body: "Beta text", Type: domain.MessageTypeText, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1, m2, m3}

	model.selectedMsgIdx = 0
	model.multiSelectedMsgs = map[string]struct{}{
		"m1": {},
		"m2": {},
		"m3": {},
	}

	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if !strings.Contains(model.previewStatus, "Copied 2 message(s)") {
		t.Errorf("Expected previewStatus to indicate 2 messages copied, got %q", model.previewStatus)
	}
}

func TestMultiSelect_DeleteForMe(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"

	m1 := domain.Message{ID: "m1", ChatID: model.activeChatID, Body: "Msg 1", Timestamp: time.Now()}
	m2 := domain.Message{ID: "m2", ChatID: model.activeChatID, Body: "Msg 2", Timestamp: time.Now()}
	m3 := domain.Message{ID: "m3", ChatID: model.activeChatID, Body: "Msg 3", Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1, m2, m3}

	model.selectedMsgIdx = 0
	model.multiSelectedMsgs = map[string]struct{}{
		"m1": {},
		"m3": {},
	}

	// Press 'd'
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if !model.confirmDelete {
		t.Fatalf("Expected confirmDelete to be true")
	}
	if model.pendingDeleteForEveryone {
		t.Errorf("Expected pendingDeleteForEveryone to be false")
	}
	if len(model.pendingDeleteMultiMsgs) != 2 {
		t.Fatalf("Expected 2 pending delete multi msgs, got %d", len(model.pendingDeleteMultiMsgs))
	}

	// Confirm with 'y'
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if model.confirmDelete {
		t.Errorf("Expected confirmDelete to be false after confirmation")
	}
	if len(model.activeMsgs) != 1 || model.activeMsgs[0].ID != "m2" {
		t.Errorf("Expected only m2 to remain in activeMsgs, got %+v", model.activeMsgs)
	}
	if len(model.multiSelectedMsgs) != 0 {
		t.Errorf("Expected multiSelectedMsgs to be cleared after deletion")
	}
}

func TestMultiSelect_DeleteForEveryone(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"

	m1 := domain.Message{ID: "m1", ChatID: model.activeChatID, Body: "My msg", IsFromMe: true, Timestamp: time.Now()}
	m2 := domain.Message{ID: "m2", ChatID: model.activeChatID, Body: "Their msg", IsFromMe: false, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1, m2}

	// 1. In direct chat, selecting only others' messages should block Shift+D
	model.selectedMsgIdx = 0
	model.multiSelectedMsgs = map[string]struct{}{
		"m2": {},
	}
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
	if model.confirmDelete {
		t.Errorf("Expected confirmDelete to NOT be set when only others' messages in direct chat")
	}
	if !strings.Contains(model.previewStatus, "only your own sent messages can be deleted") {
		t.Errorf("Expected warning status, got %q", model.previewStatus)
	}

	// 2. Selecting own message allows Shift+D
	model.multiSelectedMsgs = map[string]struct{}{
		"m1": {},
	}
	_ = model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
	if !model.confirmDelete || !model.pendingDeleteForEveryone {
		t.Fatalf("Expected confirmDelete=true and pendingDeleteForEveryone=true")
	}

	// Confirm with 'y'
	confirmCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if confirmCmd != nil {
		if batch, ok := confirmCmd().(tea.BatchMsg); ok {
			for _, c := range batch {
				if c != nil {
					_ = c()
				}
			}
		}
	}
	if len(model.activeMsgs) != 2 || !model.activeMsgs[0].IsRevoke {
		t.Errorf("Expected m1 revoked and remaining in activeMsgs, got %+v", model.activeMsgs)
	}
	if !adapter.lastDeleteForEveryone {
		t.Errorf("Expected adapter to be called with deleteForEveryone=true")
	}
}

func TestMultiSelect_SaveAttachmentsAndText(t *testing.T) {
	tmpDownloads := t.TempDir()
	t.Setenv("XDG_DOWNLOAD_DIR", tmpDownloads)

	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"
	model.activeName = "Alice"

	m1 := domain.Message{ID: "m1", ChatID: model.activeChatID, Body: "Please review the attached invoice", IsFromMe: false, Timestamp: time.Now()}
	m2 := domain.Message{ID: "m2", ChatID: model.activeChatID, Body: "[Document: test_invoice.pdf]", Type: domain.MessageTypeDocument, IsFromMe: false, Timestamp: time.Now()}
	m3 := domain.Message{ID: "m3", ChatID: model.activeChatID, Body: "Thanks in advance!", IsFromMe: true, Timestamp: time.Now()}
	model.activeMsgs = []domain.Message{m1, m2, m3}

	model.selectedMsgIdx = 0
	model.multiSelectedMsgs = map[string]struct{}{
		"m1": {},
		"m2": {},
		"m3": {},
	}

	_ = os.WriteFile("/tmp/mock_media.jpg", []byte("dummy media"), 0644)

	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if cmd == nil {
		t.Fatalf("Expected non-nil cmd on 's' for multi-selection")
	}
	if len(model.multiSelectedMsgs) != 0 {
		t.Errorf("Expected multiSelectedMsgs to be cleared after initiating save")
	}

	res := cmd()
	savedMsg, ok := res.(multiMessagesSavedMsg)
	if !ok {
		t.Fatalf("Expected multiMessagesSavedMsg result, got %T", res)
	}
	if savedMsg.MediaCount != 1 {
		t.Errorf("Expected 1 media attachment saved, got %d", savedMsg.MediaCount)
	}
	if savedMsg.TextCount != 2 {
		t.Errorf("Expected 2 text messages saved, got %d", savedMsg.TextCount)
	}
	if savedMsg.TextPath == "" {
		t.Fatalf("Expected textPath to be set")
	}
	content, err := os.ReadFile(savedMsg.TextPath)
	if err != nil {
		t.Fatalf("Failed to read saved text file: %v", err)
	}
	contentStr := string(content)
	if !strings.Contains(contentStr, "Please review the attached invoice") || !strings.Contains(contentStr, "Thanks in advance!") {
		t.Errorf("Saved text file missing message bodies:\n%s", contentStr)
	}
	if !strings.Contains(contentStr, "You") {
		t.Errorf("Saved text file missing 'You' sender:\n%s", contentStr)
	}

	// Update model with message
	model.Update(savedMsg)
	if !strings.Contains(model.previewStatus, "Saved 1 attachment(s) and 2 text message(s) to Downloads") {
		t.Errorf("Unexpected previewStatus: %q", model.previewStatus)
	}
}

func TestIncomingMessageEditReflectsAsReplyWithEditTag(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter)
	model.width = 100
	model.height = 30
	model.view = ViewChat
	model.activeChatID = "alice@s.whatsapp.net"
	model.activeName = "Alice"

	// 1. Initial message from Alice
	m1 := domain.Message{
		ID:         "M1",
		ChatID:     "alice@s.whatsapp.net",
		ChatName:   "Alice",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "See you at 5pm",
		Timestamp:  time.Now().Add(-5 * time.Minute),
	}
	model.handleIncomingMessage(m1)

	if len(model.activeMsgs) != 1 {
		t.Fatalf("Expected 1 active message, got %d", len(model.activeMsgs))
	}

	// 2. Incoming edit from official WhatsApp client
	m1Edit := domain.Message{
		ID:         "M1_EDIT_001",
		ChatID:     "alice@s.whatsapp.net",
		ChatName:   "Alice",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "See you at 6pm",
		Timestamp:  time.Now(),
		QuotedID:   "M1",
		IsEdit:     true,
	}
	model.handleIncomingMessage(m1Edit)

	// 3. Verify that the edit is reflected by appending a reply message to activeMsgs
	if len(model.activeMsgs) != 2 {
		t.Fatalf("Expected 2 active messages (original + edit reply), got %d", len(model.activeMsgs))
	}

	// Original message updated
	if model.activeMsgs[0].Body != "See you at 6pm" {
		t.Errorf("Expected original message body updated to 'See you at 6pm', got %q", model.activeMsgs[0].Body)
	}

	// Edit reply message has quoted text captured
	editMsg := model.activeMsgs[1]
	if editMsg.QuotedText != "See you at 5pm" {
		t.Errorf("Expected edit reply QuotedText to be 'See you at 5pm', got %q", editMsg.QuotedText)
	}
	if editMsg.Body != "See you at 6pm" {
		t.Errorf("Expected edit reply Body to be 'See you at 6pm', got %q", editMsg.Body)
	}

	// 4. Verify rendered chat view mentions [EDIT] in quote line
	view := model.renderChatView()
	joinedView := strings.Join(view, "\n")
	if !strings.Contains(joinedView, "[EDIT] ") || !strings.Contains(joinedView, "See you at 5pm") {
		t.Errorf("Expected rendered chat view to show '[EDIT] ... See you at 5pm', got:\n%s", joinedView)
	}
	if !strings.Contains(joinedView, "See you at 6pm") {
		t.Errorf("Expected rendered chat view to show new text 'See you at 6pm', got:\n%s", joinedView)
	}

	// 5. Test unread list inbox snippet shows [EDIT] when chat is inactive
	model.view = ViewUnreadList
	m2 := domain.Message{
		ID:         "M2",
		ChatID:     "bob@s.whatsapp.net",
		ChatName:   "Bob",
		Sender:     "bob@s.whatsapp.net",
		SenderName: "Bob",
		Body:       "Meeting at noon",
		Timestamp:  time.Now().Add(-2 * time.Minute),
	}
	model.handleIncomingMessage(m2)

	m2Edit := domain.Message{
		ID:         "M2_EDIT_001",
		ChatID:     "bob@s.whatsapp.net",
		ChatName:   "Bob",
		Sender:     "bob@s.whatsapp.net",
		SenderName: "Bob",
		Body:       "Meeting at 1pm",
		Timestamp:  time.Now(),
		QuotedID:   "M2",
		IsEdit:     true,
	}
	model.handleIncomingMessage(m2Edit)

	unreadView := model.renderUnreadListView()
	joinedUnread := strings.Join(unreadView, "\n")
	if !strings.Contains(joinedUnread, "[EDIT]") {
		t.Errorf("Expected unread inbox view to display '[EDIT]', got:\n%s", joinedUnread)
	}
}

func TestIncomingMessageRevokeReflectsAsReplyWithDeletedTag(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter)
	model.width = 100
	model.height = 30
	model.view = ViewChat
	model.activeChatID = "alice@s.whatsapp.net"
	model.activeName = "Alice"

	// 1. Initial message from Alice
	m1 := domain.Message{
		ID:         "M_REVOKE_1",
		ChatID:     "alice@s.whatsapp.net",
		ChatName:   "Alice",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "Top secret information",
		Timestamp:  time.Now().Add(-5 * time.Minute),
	}
	model.handleIncomingMessage(m1)

	if len(model.activeMsgs) != 1 {
		t.Fatalf("Expected 1 active message, got %d", len(model.activeMsgs))
	}

	// 2. Incoming revoke (delete-for-everyone)
	m1Revoke := domain.Message{
		ID:         "M_REVOKE_1",
		ChatID:     "alice@s.whatsapp.net",
		ChatName:   "Alice",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "Top secret information",
		Timestamp:  time.Now(),
		QuotedID:   "M_REVOKE_1",
		IsRevoke:   true,
	}
	model.handleIncomingMessage(m1Revoke)

	// Verify message in activeMsgs is marked IsRevoke=true and body is preserved
	if !model.activeMsgs[0].IsRevoke {
		t.Fatalf("Expected active message to have IsRevoke=true")
	}
	if model.activeMsgs[0].Body != "Top secret information" {
		t.Errorf("Expected active message body to remain %q, got %q", "Top secret information", model.activeMsgs[0].Body)
	}

	// 3. Verify rendered chat view displays [Deleted for everyone] in reply style note
	view := model.renderChatView()
	joinedView := strings.Join(view, "\n")
	if !strings.Contains(joinedView, "[Deleted for everyone]") {
		t.Errorf("Expected rendered chat view to show '[Deleted for everyone]', got:\n%s", joinedView)
	}
	if !strings.Contains(joinedView, "Top secret information") {
		t.Errorf("Expected rendered chat view to show deleted message text 'Top secret information', got:\n%s", joinedView)
	}

	// 4. Test unread list inbox snippet shows [Deleted for everyone] when chat is inactive
	model.view = ViewUnreadList
	m2 := domain.Message{
		ID:         "M_REVOKE_2",
		ChatID:     "bob@s.whatsapp.net",
		ChatName:   "Bob",
		Sender:     "bob@s.whatsapp.net",
		SenderName: "Bob",
		Body:       "Confidential file details",
		Timestamp:  time.Now().Add(-2 * time.Minute),
	}
	model.handleIncomingMessage(m2)

	m2Revoke := domain.Message{
		ID:         "M_REVOKE_2",
		ChatID:     "bob@s.whatsapp.net",
		ChatName:   "Bob",
		Sender:     "bob@s.whatsapp.net",
		SenderName: "Bob",
		Body:       "Confidential file details",
		Timestamp:  time.Now(),
		QuotedID:   "M_REVOKE_2",
		IsRevoke:   true,
	}
	model.handleIncomingMessage(m2Revoke)

	unreadView := model.renderUnreadListView()
	joinedUnread := strings.Join(unreadView, "\n")
	if !strings.Contains(joinedUnread, "[Deleted for everyone]") {
		t.Errorf("Expected unread inbox view to display '[Deleted for everyone]', got:\n%s", joinedUnread)
	}
}

func TestUnreadListMuteKeybindings(t *testing.T) {
	tmpDir := t.TempDir()
	yamlPath := filepath.Join(tmpDir, "watui.yaml")
	initialContent := `# Initial config
theme: dark
# mute:
#   - 12345@s.whatsapp.net
`
	if err := os.WriteFile(yamlPath, []byte(initialContent), 0644); err != nil {
		t.Fatalf("Failed to write initial yaml: %v", err)
	}

	cfg, err := config.Load(yamlPath)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	mock := &mockAdapter{
		mutedChats: make(map[string]bool),
	}
	model := NewModel(context.Background(), mock, cfg)
	model.view = ViewUnreadList
	model.width = 100
	model.height = 30

	testChatID := "alice@s.whatsapp.net"
	model.handleIncomingMessage(domain.Message{
		ID:         "M1",
		ChatID:     testChatID,
		ChatName:   "Alice",
		Sender:     testChatID,
		SenderName: "Alice",
		Body:       "Hey there",
		Timestamp:  time.Now(),
	})

	if len(model.chatOrder) == 0 {
		t.Fatalf("Expected chatOrder to have 1 chat")
	}

	// 1. Test 'm' keybind: toggle mute locally in watui.yaml
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})

	chat := model.unreadChats[testChatID]
	if chat == nil || !chat.IsMuted {
		t.Errorf("Expected chat.IsMuted to be true after pressing 'm'")
	}
	if !strings.Contains(model.previewStatus, "Muted Alice in watui.yaml") {
		t.Errorf("Expected status message to mention 'Muted Alice in watui.yaml', got %q", model.previewStatus)
	}

	// Check file on disk has chatID
	diskContent, err := os.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("Failed to read updated yaml: %v", err)
	}
	if !strings.Contains(string(diskContent), testChatID) {
		t.Errorf("Expected yaml on disk to contain %s, got:\n%s", testChatID, string(diskContent))
	}

	// Press 'm' again -> should toggle off (unmute locally)
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if chat.IsMuted {
		t.Errorf("Expected chat.IsMuted to be false after pressing 'm' again to unmute")
	}
	if !strings.Contains(model.previewStatus, "Unmuted Alice in watui.yaml") {
		t.Errorf("Expected status message to mention 'Unmuted Alice in watui.yaml', got %q", model.previewStatus)
	}

	// Verify file on disk no longer contains chatID
	diskContent, err = os.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("Failed to read updated yaml after unmute: %v", err)
	}
	if strings.Contains(string(diskContent), testChatID) {
		t.Errorf("Expected yaml on disk to no longer contain %s, got:\n%s", testChatID, string(diskContent))
	}

	// 2. Test 'Shift+M' (or 'M') keybind: global WhatsApp mute prompt
	mock.mutedChats = make(map[string]bool) // start with unmuted globally

	// Press Shift+M -> triggers prompt
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	if !model.promptGlobalMute {
		t.Fatalf("Expected promptGlobalMute to be true after pressing Shift+M")
	}

	// Verify rendering shows prompt
	rendered := model.renderUnreadListView()
	joinedRender := strings.Join(rendered, "\n")
	if !strings.Contains(joinedRender, "1: 1 hour, 2: 8 hours, 3: Always") {
		t.Errorf("Expected prompt options in view, got:\n%s", joinedRender)
	}

	// Test Esc cancels prompt
	model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if model.promptGlobalMute {
		t.Errorf("Expected Esc to cancel promptGlobalMute")
	}

	// Press Shift+M again, then choose '1' (1 hour)
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
	time.Sleep(10 * time.Millisecond)
	if model.promptGlobalMute {
		t.Errorf("Expected promptGlobalMute to be false after choosing 1")
	}
	if !mock.IsChatMuted(testChatID) {
		t.Errorf("Expected mock.mutedChats to contain %s", testChatID)
	}
	if mock.getLastMuteDuration() != 1*time.Hour {
		t.Errorf("Expected lastMuteDuration to be 1h, got %v", mock.getLastMuteDuration())
	}
	if !strings.Contains(model.previewStatus, "1 hour globally") {
		t.Errorf("Expected previewStatus to mention '1 hour globally', got %q", model.previewStatus)
	}

	// Press Shift+M again on globally muted chat -> toggles off (unmutes immediately)
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	time.Sleep(10 * time.Millisecond)
	if model.promptGlobalMute {
		t.Errorf("Expected pressing Shift+M on muted chat to toggle off directly without prompt")
	}
	if mock.IsChatMuted(testChatID) {
		t.Errorf("Expected mock.mutedChats to not contain %s after toggle off", testChatID)
	}
	if !strings.Contains(model.previewStatus, "Unmuted Alice globally") {
		t.Errorf("Expected previewStatus to mention 'Unmuted Alice globally', got %q", model.previewStatus)
	}

	// Press shift+m -> choose '2' (8 hours)
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}, Alt: false})
	// Try with string "shift+m"
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	time.Sleep(10 * time.Millisecond)
	if mock.getLastMuteDuration() != 8*time.Hour {
		t.Errorf("Expected lastMuteDuration to be 8h, got %v", mock.getLastMuteDuration())
	}
	if !strings.Contains(model.previewStatus, "8 hours globally") {
		t.Errorf("Expected previewStatus to mention '8 hours globally', got %q", model.previewStatus)
	}

	// Toggle off
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	time.Sleep(10 * time.Millisecond)

	// Press Shift+M -> choose '3' (Always)
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'3'}})
	time.Sleep(10 * time.Millisecond)
	if mock.getLastMuteDuration() != 0 {
		t.Errorf("Expected lastMuteDuration to be 0 (forever), got %v", mock.getLastMuteDuration())
	}
	if !strings.Contains(model.previewStatus, "permanently globally") {
		t.Errorf("Expected previewStatus to mention 'permanently globally', got %q", model.previewStatus)
	}
}

func TestUnreadListPinKeybinding(t *testing.T) {
	tmpDir := t.TempDir()
	yamlPath := filepath.Join(tmpDir, "watui.yaml")
	initialContent := `# Initial config
theme: dark
# pin:
#   - 12345@s.whatsapp.net
`
	if err := os.WriteFile(yamlPath, []byte(initialContent), 0644); err != nil {
		t.Fatalf("Failed to write initial yaml: %v", err)
	}

	cfg, err := config.Load(yamlPath)
	if err != nil {
		t.Fatalf("Failed to load config: %v", err)
	}

	mock := &mockAdapter{}
	model := NewModel(context.Background(), mock, cfg)
	model.view = ViewUnreadList
	model.width = 100
	model.height = 30

	testChatID := "alice@s.whatsapp.net"
	model.handleIncomingMessage(domain.Message{
		ID:         "M1",
		ChatID:     testChatID,
		ChatName:   "Alice",
		Sender:     testChatID,
		SenderName: "Alice",
		Body:       "Hey there",
		Timestamp:  time.Now(),
	})

	if len(model.chatOrder) == 0 {
		t.Fatalf("Expected chatOrder to have 1 chat")
	}

	// 1. Press 'p' to pin
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})

	chat := model.unreadChats[testChatID]
	if chat == nil || !chat.IsPinned {
		t.Errorf("Expected chat.IsPinned to be true after pressing 'p'")
	}
	if !strings.Contains(model.previewStatus, "Pinned Alice in watui.yaml") {
		t.Errorf("Expected previewStatus to mention 'Pinned Alice in watui.yaml', got %q", model.previewStatus)
	}
	if !model.LocalMuteToggled() {
		t.Errorf("Expected LocalMuteToggled() to be true")
	}

	// Verify disk
	diskContent, err := os.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("Failed to read updated yaml: %v", err)
	}
	if !strings.Contains(string(diskContent), testChatID) {
		t.Errorf("Expected yaml on disk to contain %s, got:\n%s", testChatID, string(diskContent))
	}

	// 2. Press 'p' again to unpin
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})

	if chat.IsPinned {
		t.Errorf("Expected chat.IsPinned to be false after pressing 'p' again")
	}
	if !strings.Contains(model.previewStatus, "Unpinned Alice in watui.yaml") {
		t.Errorf("Expected previewStatus to mention 'Unpinned Alice in watui.yaml', got %q", model.previewStatus)
	}

	// Verify disk no longer has chatID
	diskContent, err = os.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("Failed to read updated yaml after unpin: %v", err)
	}
	if strings.Contains(string(diskContent), testChatID) {
		t.Errorf("Expected yaml on disk to not contain %s, got:\n%s", testChatID, string(diskContent))
	}
}

func TestLocalPinAndMuteTriggersReloadConfig(t *testing.T) {
	tmpDir := t.TempDir()
	yamlPath := filepath.Join(tmpDir, "watui.yaml")
	cfg := &config.Config{
		SourcePath: yamlPath,
	}

	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter, cfg)

	testChatID := "123456789@s.whatsapp.net"
	model.handleIncomingMessage(domain.Message{
		ID:         "msg1",
		ChatID:     testChatID,
		ChatName:   "Bob",
		Sender:     testChatID,
		SenderName: "Bob",
		Body:       "Hello",
		Timestamp:  time.Now(),
	})

	// 1. Press 'm' to mute
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})

	// Give the async goroutine time to run
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(&adapter.reloadConfigCalls) == 0 {
		t.Errorf("Expected ReloadConfig to be called after toggling mute")
	}

	// 2. CleanupOnExit should also invoke ReloadConfig if localMuteToggled is true
	adapter.reloadConfigCalls = 0
	model.CleanupOnExit()
	if atomic.LoadInt32(&adapter.reloadConfigCalls) == 0 {
		t.Errorf("Expected ReloadConfig to be called on CleanupOnExit when local mute was toggled")
	}
}

func TestDefaultDownloadDirConfig(t *testing.T) {
	tmpDir := t.TempDir()
	customDownloadDir := filepath.Join(tmpDir, "MyCustomDownloads")
	cfg := &config.Config{
		DownloadDir: customDownloadDir,
	}

	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"
	model.activeName = "Alice"

	// Mock cached media file
	mockMediaFile := filepath.Join(tmpDir, "msg12345678_photo.jpg")
	_ = os.WriteFile(mockMediaFile, []byte("photo-data"), 0644)

	destPath, err := model.saveToDownloads(mockMediaFile)
	if err != nil {
		t.Fatalf("Failed to save to custom downloads: %v", err)
	}

	expectedSavedPath := filepath.Join(customDownloadDir, "photo.jpg")
	if !strings.HasSuffix(destPath, "photo.jpg") {
		t.Errorf("Expected destPath ending in photo.jpg, got %s", destPath)
	}
	if _, err := os.Stat(expectedSavedPath); os.IsNotExist(err) {
		t.Errorf("Expected file saved at %s", expectedSavedPath)
	}
}

func TestShiftSSaveWithFilePicker(t *testing.T) {
	tmpDir := t.TempDir()
	pickerTargetDir := filepath.Join(tmpDir, "PickedDirectory")
	_ = os.MkdirAll(pickerTargetDir, 0755)

	cfg := &config.Config{
		FilePicker: "echo " + pickerTargetDir,
	}

	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"
	model.activeName = "Alice"

	// Create a media message
	mediaMsg := domain.Message{
		ID:        "media1",
		ChatID:    model.activeChatID,
		Body:      "[Image: picture.png]",
		Type:      domain.MessageTypeImage,
		IsFromMe:  false,
		Timestamp: time.Now(),
	}
	model.activeMsgs = []domain.Message{mediaMsg}
	model.selectedMsgIdx = 0

	// 1. In hover mode, press 'Shift+s' / 'S'
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'S'}})
	if cmd == nil {
		t.Fatalf("Expected non-nil tea.Cmd on 'S' in hover mode")
	}

	// 2. Simulate saveLocationPickedMsg
	resMsg, _ := model.Update(saveLocationPickedMsg{
		ChosenPath: pickerTargetDir,
		SaveTarget: saveTargetData{
			Mode:    "single_msg",
			Message: mediaMsg,
		},
	})
	updated := resMsg.(*Model)
	if !strings.Contains(updated.previewStatus, "Downloading & saving image") {
		t.Errorf("Expected previewStatus to reflect download, got %q", updated.previewStatus)
	}

	// 3. Test confirmSave mode with Shift+s
	cachedFile := filepath.Join(tmpDir, "previewed.jpg")
	_ = os.WriteFile(cachedFile, []byte("previewed-bytes"), 0644)
	model.confirmSave = true
	model.pendingSavePath = cachedFile

	res, shiftSCmd := model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'S'}})
	model = res.(*Model)
	if shiftSCmd == nil {
		t.Fatalf("Expected non-nil cmd on 'S' during confirmSave")
	}
	if model.confirmSave {
		t.Errorf("Expected confirmSave to be false after 'S'")
	}

	// 4. Test cancel on picker
	resMsg, _ = model.Update(saveLocationPickedMsg{
		ChosenPath: "",
		SaveTarget: saveTargetData{Mode: "cached_file", CachedPath: cachedFile},
	})
	updated = resMsg.(*Model)
	if updated.previewStatus != "Save cancelled" {
		t.Errorf("Expected 'Save cancelled', got %q", updated.previewStatus)
	}
}

func TestCreateSavePlaceholderFile(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. Create initial placeholder
	p1, err := createSavePlaceholderFile(tmpDir, "report.pdf")
	if err != nil {
		t.Fatalf("createSavePlaceholderFile failed: %v", err)
	}
	if filepath.Base(p1) != "report.pdf" {
		t.Errorf("Expected report.pdf, got %s", filepath.Base(p1))
	}
	content, err := os.ReadFile(p1)
	if err != nil {
		t.Fatalf("Failed to read placeholder file: %v", err)
	}
	if !strings.Contains(string(content), "watui save instructions") {
		t.Errorf("Expected placeholder file to contain save instructions, got %q", string(content))
	}

	// 2. Second file with same name avoids collision by appending _1
	p2, err := createSavePlaceholderFile(tmpDir, "report.pdf")
	if err != nil {
		t.Fatalf("createSavePlaceholderFile failed on collision: %v", err)
	}
	if filepath.Base(p2) != "report.pdf_1" && filepath.Base(p2) != "report_1.pdf" {
		t.Errorf("Expected non-conflicting filename for collision, got %s", filepath.Base(p2))
	}
}

func TestBuildTerminalSavePickerCmd(t *testing.T) {
	// 1. Single file save with Yazi
	cmd, outPath, cwdPath, err := buildTerminalSavePickerCmd("yazi", "yazi", "/tmp/save/photo.jpg", false)
	if err != nil {
		t.Fatalf("buildTerminalSavePickerCmd failed: %v", err)
	}
	defer func() {
		_ = os.Remove(outPath)
		if cwdPath != "" {
			_ = os.Remove(cwdPath)
		}
	}()

	if cmd.Path != "yazi" && !strings.HasSuffix(cmd.Path, "yazi") {
		t.Errorf("Expected cmd to execute yazi, got %q", cmd.Path)
	}
	// Check args contain --chooser-file and the target file path
	hasChooser := false
	hasTarget := false
	for _, arg := range cmd.Args {
		if strings.HasPrefix(arg, "--chooser-file=") {
			hasChooser = true
		}
		if arg == "/tmp/save/photo.jpg" {
			hasTarget = true
		}
	}
	if !hasChooser || !hasTarget {
		t.Errorf("Expected yazi args to contain --chooser-file and target file, got %v", cmd.Args)
	}

	// 2. Directory save with Yazi (multi messages)
	cmdDir, outDir, cwdDir, err := buildTerminalSavePickerCmd("yazi", "yazi", "/tmp/save", true)
	if err != nil {
		t.Fatalf("buildTerminalSavePickerCmd directory failed: %v", err)
	}
	defer func() {
		_ = os.Remove(outDir)
		if cwdDir != "" {
			_ = os.Remove(cwdDir)
		}
	}()
	hasCwdFile := false
	for _, arg := range cmdDir.Args {
		if strings.HasPrefix(arg, "--cwd-file=") {
			hasCwdFile = true
		}
	}
	if !hasCwdFile {
		t.Errorf("Expected yazi directory mode to contain --cwd-file, got %v", cmdDir.Args)
	}

	// 3. Wrapper script format (xdg-desktop-portal-termfilechooser style)
	wrapperCmd, outWrap, _, err := buildTerminalSavePickerCmd("sh", "yazi-wrapper.sh", "/tmp/save/photo.jpg", false)
	if err != nil {
		t.Fatalf("buildTerminalSavePickerCmd wrapper failed: %v", err)
	}
	defer func() { _ = os.Remove(outWrap) }()
	// Check wrapper arguments: multiple=0, directory=0, save=1
	foundSaveFlag := false
	for _, a := range wrapperCmd.Args {
		if a == "1" {
			foundSaveFlag = true
		}
	}
	if !foundSaveFlag {
		t.Errorf("Expected wrapper script args to contain save flag '1', got %v", wrapperCmd.Args)
	}
}

func TestSaveLocationPickedDirectFileAndPlaceholderCleanup(t *testing.T) {
	tmpDir := t.TempDir()
	sourceFile := filepath.Join(tmpDir, "source.jpg")
	_ = os.WriteFile(sourceFile, []byte("real-image-data"), 0644)

	placeholderFile := filepath.Join(tmpDir, "placeholder.jpg")
	_ = os.WriteFile(placeholderFile, []byte("instructions"), 0644)

	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)

	// 1. Chosen path is the placeholder file: placeholder is overwritten with source content
	resMsg, _ := model.Update(saveLocationPickedMsg{
		ChosenPath: placeholderFile,
		SaveTarget: saveTargetData{
			Mode:            "cached_file",
			CachedPath:      sourceFile,
			PlaceholderPath: placeholderFile,
		},
	})
	m := resMsg.(*Model)
	if !strings.Contains(m.previewStatus, "Saved to") {
		t.Errorf("Expected 'Saved to', got %q", m.previewStatus)
	}
	data, _ := os.ReadFile(placeholderFile)
	if string(data) != "real-image-data" {
		t.Errorf("Expected placeholder file to be overwritten with real-image-data, got %q", string(data))
	}

	// 2. Chosen path is a DIFFERENT file (user moved or selected another file): placeholder is cleaned up
	placeholder2 := filepath.Join(tmpDir, "placeholder2.jpg")
	_ = os.WriteFile(placeholder2, []byte("instructions2"), 0644)
	chosenFile := filepath.Join(tmpDir, "destination.jpg")

	resMsg, _ = model.Update(saveLocationPickedMsg{
		ChosenPath: chosenFile,
		SaveTarget: saveTargetData{
			Mode:            "cached_file",
			CachedPath:      sourceFile,
			PlaceholderPath: placeholder2,
		},
	})
	m = resMsg.(*Model)
	if !strings.Contains(m.previewStatus, "Saved to") {
		t.Errorf("Expected 'Saved to', got %q", m.previewStatus)
	}
	if _, err := os.Stat(placeholder2); !os.IsNotExist(err) {
		t.Errorf("Expected old placeholder %s to be removed, but still exists", placeholder2)
	}
	data2, _ := os.ReadFile(chosenFile)
	if string(data2) != "real-image-data" {
		t.Errorf("Expected destination file to contain real-image-data, got %q", string(data2))
	}

	// 3. User cancels save (ChosenPath is empty): placeholder is removed
	placeholder3 := filepath.Join(tmpDir, "placeholder3.jpg")
	_ = os.WriteFile(placeholder3, []byte("instructions3"), 0644)

	resMsg, _ = model.Update(saveLocationPickedMsg{
		ChosenPath: "",
		SaveTarget: saveTargetData{
			Mode:            "cached_file",
			CachedPath:      sourceFile,
			PlaceholderPath: placeholder3,
		},
	})
	m = resMsg.(*Model)
	if m.previewStatus != "Save cancelled" {
		t.Errorf("Expected 'Save cancelled', got %q", m.previewStatus)
	}
	if _, err := os.Stat(placeholder3); !os.IsNotExist(err) {
		t.Errorf("Expected placeholder %s to be deleted on cancel, but still exists", placeholder3)
	}
}

func TestEphemeralSlashCommands(t *testing.T) {
	mock := &mockAdapter{
		ephemeralChats: make(map[string]uint32),
	}
	model := NewModel(context.Background(), mock)
	model.activeChatID = "123456@s.whatsapp.net"

	// 1. /ephemeral status when off
	model.input.SetValue("/ephemeral status")
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Errorf("Expected no async command for status query")
	}
	if !strings.Contains(model.previewStatus, "off") {
		t.Errorf("Expected status to indicate off, got %q", model.previewStatus)
	}

	// 2. /ephemeral 24h
	model.input.SetValue("/ephemeral 24h")
	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("Expected async command for /ephemeral 24h")
	}
	resMsg := cmd()
	setRes, ok := resMsg.(ephemeralSetResultMsg)
	if !ok || setRes.Timer != 86400 || setRes.Err != nil {
		t.Fatalf("Expected ephemeralSetResultMsg with timer 86400, got %+v", resMsg)
	}
	updMsg, _ := model.Update(setRes)
	m := updMsg.(*Model)
	if !strings.Contains(m.previewStatus, "24h") {
		t.Errorf("Expected previewStatus to show 24h, got %q", m.previewStatus)
	}
	if mock.GetChatEphemeralTimer("123456@s.whatsapp.net") != 86400 {
		t.Errorf("Expected adapter to have timer 86400, got %d", mock.GetChatEphemeralTimer("123456@s.whatsapp.net"))
	}

	// 3. /ephemeral with no args re-applies current timer
	model.input.SetValue("/ephemeral")
	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("Expected async command for /ephemeral reapply")
	}
	if !strings.Contains(model.previewStatus, "Re-applying") {
		t.Errorf("Expected previewStatus to indicate re-applying, got %q", model.previewStatus)
	}

	// 4. /ephemeral off
	model.input.SetValue("/ephemeral off")
	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatalf("Expected async command for /ephemeral off")
	}
	resMsg = cmd()
	setRes, ok = resMsg.(ephemeralSetResultMsg)
	if !ok || setRes.Timer != 0 || setRes.Err != nil {
		t.Fatalf("Expected ephemeralSetResultMsg with timer 0, got %+v", resMsg)
	}
	updMsg, _ = model.Update(setRes)
	m = updMsg.(*Model)
	if !strings.Contains(m.previewStatus, "turned off") {
		t.Errorf("Expected previewStatus to show turned off, got %q", m.previewStatus)
	}

	// 5. Invalid option
	model.input.SetValue("/ephemeral banana")
	cmd = model.updateChat(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd != nil {
		t.Errorf("Expected no command for invalid option")
	}
	if !strings.Contains(model.previewStatus, "Invalid option") {
		t.Errorf("Expected previewStatus to show Invalid option, got %q", model.previewStatus)
	}
}

func TestMessageReceiptModal(t *testing.T) {
	adapter := &mockAdapter{
		receipts: map[string]*domain.MessageReceiptDetails{
			"MSG_INFO_1": {
				MessageID:   "MSG_INFO_1",
				DeliveredAt: time.Now().Add(-2 * time.Minute),
				ReadAt:      time.Now().Add(-1 * time.Minute),
				Delivered: []domain.MessageReceipt{
					{UserName: "Alice", Timestamp: time.Now().Add(-2 * time.Minute)},
				},
				Read: []domain.MessageReceipt{
					{UserName: "Alice", Timestamp: time.Now().Add(-1 * time.Minute)},
				},
			},
		},
	}
	model := NewModel(context.Background(), adapter)
	model.width = 100
	model.height = 30

	model.activeChatID = "123@s.whatsapp.net"
	model.activeName = "Alice"
	model.activeMsgs = []domain.Message{
		{
			ID:        "MSG_INFO_1",
			ChatID:    "123@s.whatsapp.net",
			Sender:    "me@s.whatsapp.net",
			IsFromMe:  true,
			Body:      "Hello receipt test",
			Timestamp: time.Now().Add(-5 * time.Minute),
			Status:    domain.MessageStatusRead,
		},
	}
	model.view = ViewChat
	model.selectedMsgIdx = 0

	// 1. Press 'i' while hovering message
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
	if !model.showReceiptModal {
		t.Fatalf("Expected showReceiptModal to be true")
	}
	if !model.receiptLoading {
		t.Errorf("Expected receiptLoading to be true before cmd execution")
	}
	if cmd == nil {
		t.Fatalf("Expected async cmd to fetch receipts")
	}

	// 2. Execute cmd and handle receiptDetailsMsg
	resMsg := cmd()
	upd, _ := model.Update(resMsg)
	m := upd.(*Model)

	if m.receiptLoading {
		t.Errorf("Expected receiptLoading to be false after receiptDetailsMsg")
	}
	if m.receiptDetails == nil || m.receiptDetails.MessageID != "MSG_INFO_1" {
		t.Fatalf("Expected receiptDetails loaded for MSG_INFO_1, got %+v", m.receiptDetails)
	}

	// 3. Render modal
	modalLines := m.renderReceiptModal(80, 20)
	modalView := strings.Join(modalLines, "\n")
	if !strings.Contains(modalView, "Message Info") {
		t.Errorf("Expected modal to contain 'Message Info', got: %s", modalView)
	}
	if !strings.Contains(modalView, "Read") || !strings.Contains(modalView, "Delivered") {
		t.Errorf("Expected modal to contain 'Read' and 'Delivered', got: %s", modalView)
	}

	// 4. Close modal with 'q' or 'esc' or 'i'
	m.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if m.showReceiptModal {
		t.Errorf("Expected showReceiptModal to be false after pressing q")
	}

	// 5. Attempt pressing 'i' on incoming message (IsFromMe: false) -> should not open
	m.activeMsgs = append(m.activeMsgs, domain.Message{
		ID:       "MSG_INCOMING",
		ChatID:   "123@s.whatsapp.net",
		Sender:   "123@s.whatsapp.net",
		IsFromMe: false,
		Body:     "Them message",
	})
	m.selectedMsgIdx = 1
	m.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'i'}})
	if m.showReceiptModal {
		t.Errorf("Expected showReceiptModal to be false for incoming messages")
	}
	if !strings.Contains(m.previewStatus, "only available for your sent messages") {
		t.Errorf("Expected previewStatus notice for incoming message info, got: %s", m.previewStatus)
	}
}

func TestHeaderPresenceDisplay(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 100
	model.height = 30

	model.activeChatID = "alice@s.whatsapp.net"
	model.activeName = "Alice"
	model.view = ViewChat

	// 1. Initially no presence available -> no online/last-seen badge
	view := model.View()
	if strings.Contains(view, "[online]") || strings.Contains(view, "[last seen") {
		t.Errorf("Expected no presence badge initially, got: %s", view)
	}

	// 2. User comes online
	upd, _ := model.Update(domain.UserPresence{
		JID:      "alice@s.whatsapp.net",
		IsOnline: true,
	})
	m := upd.(*Model)
	view = m.View()
	if !strings.Contains(view, "[online]") {
		t.Errorf("Expected [online] badge when user is online, got: %s", view)
	}

	// 3. User goes offline with last-seen timestamp
	lastSeen := time.Now().Add(-10 * time.Minute)
	upd, _ = m.Update(domain.UserPresence{
		JID:      "alice@s.whatsapp.net",
		IsOnline: false,
		LastSeen: lastSeen,
	})
	m = upd.(*Model)
	view = m.View()
	if !strings.Contains(view, "[last seen") {
		t.Errorf("Expected [last seen] badge when last seen timestamp present, got: %s", view)
	}

	// 4. Privacy: user hides online/last-seen (unavailable with zero LastSeen) -> badge disappears
	upd, _ = m.Update(domain.UserPresence{
		JID:      "alice@s.whatsapp.net",
		IsOnline: false,
		LastSeen: time.Time{},
	})
	m = upd.(*Model)
	view = m.View()
	if strings.Contains(view, "[online]") || strings.Contains(view, "[last seen") {
		t.Errorf("Expected presence badge to be hidden for privacy, got: %s", view)
	}
}

func TestPinnedChatsShownEvenIfArchived(t *testing.T) {
	cfg := &config.Config{
		Pin: []string{"archived-group@g.us", "active-user@s.whatsapp.net"},
	}
	m := NewModel(context.Background(), &mockAdapter{}, cfg)
	m.unreadChats = map[string]*UnreadChat{
		"archived-group@g.us": {
			ChatID:     "archived-group@g.us",
			Name:       "Archived Pinned Group",
			IsGroup:    true,
			IsPinned:   true,
			IsArchived: true,
		},
		"active-user@s.whatsapp.net": {
			ChatID:     "active-user@s.whatsapp.net",
			Name:       "Active User",
			IsPinned:   true,
			IsArchived: false,
		},
	}
	m.sortChatOrderLocked()
	m.width = 120
	m.height = 40

	if len(m.chatOrder) != 2 {
		t.Fatalf("Expected 2 chats in chatOrder, got %d", len(m.chatOrder))
	}
	if m.chatOrder[0] != "archived-group@g.us" {
		t.Errorf("Expected first chat to be archived-group@g.us, got %s", m.chatOrder[0])
	}
	if m.chatOrder[1] != "active-user@s.whatsapp.net" {
		t.Errorf("Expected second chat to be active-user@s.whatsapp.net, got %s", m.chatOrder[1])
	}

	view := m.View()
	if !strings.Contains(view, "Archived Pinned Group") {
		t.Errorf("Expected view to contain 'Archived Pinned Group', got: %s", view)
	}
	// Pinned chats should not have [Archived] prefix in normal view
	if strings.Contains(view, "[Archived] Archived Pinned Group") {
		t.Errorf("Did not expect '[Archived]' label on pinned chat in view, got: %s", view)
	}
}

func TestRevokeMessageDoesNotDuplicateOnExitAndReenterChat(t *testing.T) {
	cfg := &config.Config{}
	m := NewModel(context.Background(), &mockAdapter{}, cfg)
	m.width = 100
	m.height = 30

	msg1 := domain.Message{
		ID:         "MSG_REVOKE_1",
		ChatID:     "user1@s.whatsapp.net",
		ChatName:   "User One",
		Sender:     "user1@s.whatsapp.net",
		SenderName: "User One",
		Body:       "Top secret message",
		Timestamp:  time.Now(),
	}

	// 1. Receive message
	m.handleIncomingMessage(msg1)
	if len(m.chatOrder) != 1 {
		t.Fatalf("Expected 1 chat in chatOrder, got %d", len(m.chatOrder))
	}

	// 2. Open chat and read it
	m.updateUnreadList(tea.KeyMsg{Type: tea.KeyEnter})
	if m.view != ViewChat {
		t.Fatalf("Expected view to be ViewChat, got %v", m.view)
	}
	if len(m.activeMsgs) != 1 {
		t.Fatalf("Expected 1 message in activeMsgs, got %d", len(m.activeMsgs))
	}

	// 3. Return back to chats menu (ViewUnreadList)
	m.updateChat(tea.KeyMsg{Type: tea.KeyEsc})
	if m.view != ViewUnreadList {
		t.Fatalf("Expected view to be ViewUnreadList, got %v", m.view)
	}

	// 4. Sender revokes the message for everyone while user is in chats menu
	revokeMsg := domain.Message{
		ID:         "MSG_REVOKE_1",
		ChatID:     "user1@s.whatsapp.net",
		ChatName:   "User One",
		Sender:     "user1@s.whatsapp.net",
		SenderName: "User One",
		Body:       "Top secret message",
		QuotedID:   "MSG_REVOKE_1",
		IsRevoke:   true,
		Timestamp:  time.Now(),
	}
	m.handleIncomingMessage(revokeMsg)

	// 5. User enters the chat again
	m.updateUnreadList(tea.KeyMsg{Type: tea.KeyEnter})
	if m.view != ViewChat {
		t.Fatalf("Expected view to be ViewChat, got %v", m.view)
	}

	// Verify no duplicates: exactly 1 message in activeMsgs and chat.Messages
	if len(m.activeMsgs) != 1 {
		t.Fatalf("Expected exactly 1 message in activeMsgs (no duplicate), but got %d", len(m.activeMsgs))
	}
	if !m.activeMsgs[0].IsRevoke {
		t.Errorf("Expected activeMsgs[0].IsRevoke to be true")
	}
	if m.activeMsgs[0].Body != "Top secret message" {
		t.Errorf("Expected activeMsgs[0].Body to be 'Top secret message', got %q", m.activeMsgs[0].Body)
	}

	chat := m.unreadChats["user1@s.whatsapp.net"]
	if chat != nil && len(chat.Messages) != 1 {
		t.Errorf("Expected exactly 1 message in chat.Messages, got %d", len(chat.Messages))
	}

	// 6. Verify rendered chat view has exactly one [Deleted for everyone] tag
	view := m.View()
	count := strings.Count(view, "[Deleted for everyone]")
	if count != 1 {
		t.Errorf("Expected exactly 1 '[Deleted for everyone]' tag in chat view, got %d (view:\n%s)", count, view)
	}
}

func TestOutgoingMessageDeleteForEveryoneReflectsAsReplyWithDeletedTag(t *testing.T) {
	adapter := &mockAdapter{archivedChats: make(map[string]bool)}
	cfg := &config.Config{}
	model := NewModel(context.Background(), adapter, cfg)
	model.width = 100
	model.height = 30
	model.view = ViewChat
	model.activeChatID = "friend@s.whatsapp.net"
	model.activeName = "Friend"

	// 1. Own sent message
	m1 := domain.Message{
		ID:         "OUTGOING_REVOKE_1",
		ChatID:     model.activeChatID,
		ChatName:   "Friend",
		Sender:     "You",
		SenderName: "You",
		Body:       "Important proposal details",
		Timestamp:  time.Now().Add(-1 * time.Minute),
		IsFromMe:   true,
	}
	model.activeMsgs = []domain.Message{m1}
	model.selectedMsgIdx = 0

	// 2. Press 'D' (Shift+D) to trigger delete for everyone
	cmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
	if cmd != nil {
		t.Fatalf("Expected nil cmd awaiting confirmation for 'D'")
	}
	if !model.confirmDelete || !model.pendingDeleteForEveryone {
		t.Fatalf("Expected confirmDelete=true and pendingDeleteForEveryone=true")
	}

	// 3. Confirm with 'y'
	confirmCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if confirmCmd == nil {
		t.Fatalf("Expected non-nil cmd after confirming 'y'")
	}

	// 4. Verify message is NOT removed from activeMsgs, but marked IsRevoke=true with Body preserved
	if len(model.activeMsgs) != 1 {
		t.Fatalf("Expected message to remain in activeMsgs, got len=%d", len(model.activeMsgs))
	}
	if !model.activeMsgs[0].IsRevoke {
		t.Fatalf("Expected activeMsgs[0].IsRevoke to be true")
	}
	if model.activeMsgs[0].Body != "Important proposal details" {
		t.Fatalf("Expected active message body to be preserved as 'Important proposal details', got %q", model.activeMsgs[0].Body)
	}

	// 5. Verify rendered chat view displays [Deleted for everyone] reply-type artifact and original body
	chatView := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(chatView, "[Deleted for everyone]") {
		t.Errorf("Expected chat view to contain '[Deleted for everyone]', got:\n%s", chatView)
	}
	if !strings.Contains(chatView, "Important proposal details") {
		t.Errorf("Expected chat view to display original body 'Important proposal details', got:\n%s", chatView)
	}

	// 6. Verify cannot edit deleted message
	editCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if editCmd != nil {
		t.Errorf("Expected nil cmd when editing deleted message")
	}
	if model.previewStatus != "Cannot edit deleted message" {
		t.Errorf("Expected previewStatus 'Cannot edit deleted message', got %q", model.previewStatus)
	}

	// 7. Verify cannot delete for everyone again
	delEveryoneCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
	if delEveryoneCmd != nil {
		t.Errorf("Expected nil cmd when deleting already revoked message for everyone")
	}
	if model.previewStatus != "Message already deleted for everyone (press 'd' to delete for you)" {
		t.Errorf("Expected previewStatus 'Message already deleted for everyone (press 'd' to delete for you)', got %q", model.previewStatus)
	}

	// 8. Press 'd' to delete for me -> now it should be removed completely
	delForMeCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if delForMeCmd != nil {
		t.Fatalf("Expected nil cmd awaiting confirmation for 'd'")
	}
	confirmForMeCmd := model.updateChat(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if confirmForMeCmd == nil {
		t.Fatalf("Expected non-nil cmd after confirming 'y' for 'd'")
	}
	if len(model.activeMsgs) != 0 {
		t.Errorf("Expected message to be removed from activeMsgs after delete for me, got len=%d", len(model.activeMsgs))
	}
}

func TestUnfocusedNotificationFocusEvents(t *testing.T) {
	origNotify := notifyUnfocusedFunc
	origOSFocus := osTerminalFocusedFunc
	defer func() {
		notifyUnfocusedFunc = origNotify
		osTerminalFocusedFunc = origOSFocus
	}()

	// First verify DECSET 1004 FocusMsg/BlurMsg path (macOS/Linux).
	osTerminalFocusedFunc = func() (bool, bool) { return true, false }

	notifiedCh := make(chan domain.Message, 5)
	notifyUnfocusedFunc = func(cfg *config.Config, msg domain.Message) {
		notifiedCh <- msg
	}

	cfg := &config.Config{
		Notifications: config.NotificationConfig{
			Enabled:             true,
			Sound:               true,
			NotifyWhenUnfocused: true,
		},
	}
	model := NewModel(context.Background(), &mockAdapter{}, cfg)

	// 1. In ViewUnreadList while terminal IS focused -> should NOT notify
	model.handleIncomingMessage(domain.Message{
		ID:         "F0",
		ChatID:     "alice@s.whatsapp.net",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "in unread list while focused",
		Timestamp:  time.Now(),
	})
	select {
	case m := <-notifiedCh:
		t.Fatalf("did not expect notification in unread list while terminal is focused, got %+v", m)
	case <-time.After(40 * time.Millisecond):
	}

	// Open Alice's chat in ViewChat
	model.view = ViewChat
	model.activeChatID = "alice@s.whatsapp.net"

	// 2. Focused in ViewChat (Alice) -> message from Bob should NOT notify either
	model.handleIncomingMessage(domain.Message{
		ID:         "F_OTHER",
		ChatID:     "bob@s.whatsapp.net",
		Sender:     "bob@s.whatsapp.net",
		SenderName: "Bob",
		Body:       "message from another chat while focused",
		Timestamp:  time.Now(),
	})
	select {
	case m := <-notifiedCh:
		t.Fatalf("did not expect notification for another chat while terminal is focused, got %+v", m)
	case <-time.After(40 * time.Millisecond):
	}

	// 3. Focused in ViewChat (Alice) -> message from Alice should NOT notify
	model.handleIncomingMessage(domain.Message{
		ID:         "F1",
		ChatID:     "alice@s.whatsapp.net",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "while focused on active chat",
		Timestamp:  time.Now(),
	})
	select {
	case m := <-notifiedCh:
		t.Fatalf("did not expect notification while focused on Alice's active chat, got %+v", m)
	case <-time.After(40 * time.Millisecond):
	}

	// 4. Blur terminal while in ViewChat -> SHOULD notify (for both active and other chats)
	model.Update(tea.BlurMsg{})
	if model.terminalFocused {
		t.Fatalf("expected terminalFocused=false after BlurMsg")
	}
	model.handleIncomingMessage(domain.Message{
		ID:         "F2",
		ChatID:     "alice@s.whatsapp.net",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "while blurred",
		Timestamp:  time.Now(),
	})
	select {
	case m := <-notifiedCh:
		if m.ID != "F2" {
			t.Fatalf("expected notification for F2, got %q", m.ID)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected notification while terminal is blurred")
	}

	model.handleIncomingMessage(domain.Message{
		ID:         "F2_BOB",
		ChatID:     "bob@s.whatsapp.net",
		Sender:     "bob@s.whatsapp.net",
		SenderName: "Bob",
		Body:       "from bob while blurred",
		Timestamp:  time.Now(),
	})
	select {
	case m := <-notifiedCh:
		if m.ID != "F2_BOB" {
			t.Fatalf("expected notification for F2_BOB, got %q", m.ID)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected notification from Bob while terminal is blurred")
	}

	// 5. Focus terminal again -> should NOT notify
	model.Update(tea.FocusMsg{})
	if !model.terminalFocused {
		t.Fatalf("expected terminalFocused=true after FocusMsg")
	}
	model.handleIncomingMessage(domain.Message{
		ID:         "F3",
		ChatID:     "alice@s.whatsapp.net",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "refocused",
		Timestamp:  time.Now(),
	})
	select {
	case m := <-notifiedCh:
		t.Fatalf("did not expect notification after FocusMsg, got %+v", m)
	case <-time.After(40 * time.Millisecond):
	}

	// 6. OS focus fallback path (Windows/X11/macOS): even if Bubble Tea keeps terminalFocused=true,
	// osTerminalFocusedFunc returning (false, true) triggers notification.
	osTerminalFocusedFunc = func() (bool, bool) { return false, true }
	model.handleIncomingMessage(domain.Message{
		ID:         "F4",
		ChatID:     "alice@s.whatsapp.net",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "unfocused via OS check",
		Timestamp:  time.Now(),
	})
	select {
	case m := <-notifiedCh:
		if m.ID != "F4" {
			t.Fatalf("expected notification for F4, got %q", m.ID)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected notification when OS focus check reports unfocused")
	}
}

func TestUnfocusedActiveChatDefersMarkReadUntilFocus(t *testing.T) {
	adapter := &mockAdapter{
		markReadCh: make(chan []string, 4),
	}
	cfg := &config.Config{
		Notifications: config.NotificationConfig{
			Enabled:             false,
			NotifyWhenUnfocused: true,
		},
	}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = "alice@s.whatsapp.net"

	// Blur terminal -> incoming message in active chat must NOT send MarkRead yet.
	model.Update(tea.BlurMsg{})
	model.handleIncomingMessage(domain.Message{
		ID:         "BLUR_READ_1",
		ChatID:     "alice@s.whatsapp.net",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Body:       "hello while away",
		Timestamp:  time.Now(),
	})

	select {
	case ids := <-adapter.markReadCh:
		t.Fatalf("expected MarkRead to be deferred while blurred, got %v", ids)
	case <-time.After(60 * time.Millisecond):
	}

	// Refocus terminal -> deferred MarkRead flushes immediately.
	model.Update(tea.FocusMsg{})
	select {
	case ids := <-adapter.markReadCh:
		if len(ids) != 1 || ids[0] != "BLUR_READ_1" {
			t.Fatalf("expected flushed MarkRead for BLUR_READ_1, got %v", ids)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected deferred MarkRead to flush upon FocusMsg")
	}
}

func TestViewOnceMessageDisplay(t *testing.T) {
	model := NewModel(context.Background(), &mockAdapter{})
	model.width = 100
	model.height = 30

	voMsg := domain.Message{
		ID:         "VO_1",
		ChatID:     "alice@s.whatsapp.net",
		ChatName:   "Alice",
		Sender:     "alice@s.whatsapp.net",
		SenderName: "Alice",
		Timestamp:  time.Now(),
		Type:       domain.MessageTypeImage,
		Body:       "[Image]",
		IsViewOnce: true,
	}
	model.handleIncomingMessage(voMsg)

	// Unread list snippet should display [1 time message]
	unread := strings.Join(model.renderUnreadListView(), "\n")
	if !strings.Contains(unread, "[1 time message]") {
		t.Errorf("expected unread list to display '[1 time message]', got:\n%s", unread)
	}

	// Chat view header should display [1 time message]
	model.view = ViewChat
	model.activeChatID = voMsg.ChatID
	model.activeName = "Alice"
	model.activeMsgs = []domain.Message{voMsg}
	chatView := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(chatView, "[1 time message]") {
		t.Errorf("expected chat view to display '[1 time message]', got:\n%s", chatView)
	}
}

func TestChatHoverHintsWrapWithinContentWidth(t *testing.T) {
	model := NewModel(context.Background(), &mockAdapter{})
	model.width = 80
	model.height = 24
	model.view = ViewChat
	model.activeChatID = "alice@s.whatsapp.net"
	model.activeName = "Alice"
	model.activeMsgs = []domain.Message{
		{
			ID:         "M1",
			ChatID:     "alice@s.whatsapp.net",
			Sender:     "alice@s.whatsapp.net",
			SenderName: "Alice",
			Timestamp:  time.Now(),
			Type:       domain.MessageTypeImage,
			Body:       "[Image]",
		},
	}
	model.selectedMsgIdx = 0

	lines := model.renderChatView()
	cw := model.contentWidth()
	joined := strings.Join(lines, "\n")

	if !strings.Contains(joined, "[p] Preview") || !strings.Contains(joined, "[w] Open") || !strings.Contains(joined, "[s] Save") {
		t.Errorf("expected contextual media hover hints, got:\n%s", joined)
	}
	if strings.Contains(joined, "[e] Edit") || strings.Contains(joined, "[i] Info") || strings.Contains(joined, "[j/k] Msg") || strings.Contains(joined, "[Space] Select") {
		t.Errorf("expected irrelevant/verbose hover hints omitted for received media, got:\n%s", joined)
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w > cw {
			t.Errorf("line %d exceeds contentWidth (%d > %d): %q", i, w, cw, l)
		}
	}

	// Plain text hover should omit media-only preview/open hints and include copy/reply
	model.activeMsgs[0].Type = domain.MessageTypeText
	model.activeMsgs[0].Body = "plain text"
	textHoverJoined := strings.Join(model.renderChatView(), "\n")
	if strings.Contains(textHoverJoined, "[w] Open") || strings.Contains(textHoverJoined, "[p] Preview") {
		t.Errorf("expected media hover hints omitted for plain text, got:\n%s", textHoverJoined)
	}
	if !strings.Contains(textHoverJoined, "[r] Reply") || !strings.Contains(textHoverJoined, "[y] Copy") || strings.Contains(textHoverJoined, "[l] Link") {
		t.Errorf("expected contextual text hover hints without link hint, got:\n%s", textHoverJoined)
	}

	// Group received message shows [Alt+R] Priv reply; sent message omits [Alt+R] and shows [e] Edit, [l] Link, [i] Info, [d/D] Del
	model.activeChatID = "group@g.us"
	groupRecvJoined := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(groupRecvJoined, "[Alt+R] Priv reply") {
		t.Errorf("expected [Alt+R] Priv reply for received group message, got:\n%s", groupRecvJoined)
	}

	model.activeMsgs[0].IsFromMe = true
	model.activeMsgs[0].Body = "check https://example.com"
	sentLinkJoined := strings.Join(model.renderChatView(), "\n")
	if strings.Contains(sentLinkJoined, "[Alt+R] Priv reply") {
		t.Errorf("expected [Alt+R] Priv reply omitted on own sent message, got:\n%s", sentLinkJoined)
	}
	for _, want := range []string{"[e] Edit", "[l] Link", "[i] Info", "[d/D] Del"} {
		if !strings.Contains(sentLinkJoined, want) {
			t.Errorf("expected %q for sent message with link, got:\n%s", want, sentLinkJoined)
		}
	}
}

func TestUnreadListWrappedFooterFitsCanvasHeight(t *testing.T) {
	model := NewModel(context.Background(), &mockAdapter{})
	model.width = 48
	model.height = 18
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("1000%d@s.whatsapp.net", i)
		model.unreadChats[id] = &UnreadChat{
			ChatID:       id,
			Name:         fmt.Sprintf("Contact %d", i),
			UnreadCount:  1,
			LastReceived: time.Now(),
			Messages:     []domain.Message{{ID: fmt.Sprintf("M%d", i), Body: "hi"}},
		}
	}
	model.sortChatOrderLocked()
	model.confirmDocAction = true

	lines := model.renderUnreadListView()
	if len(lines) > model.maxCanvasHeight() {
		t.Fatalf("expected wrapped unread footer to fit within maxCanvasHeight (%d), got %d lines", model.maxCanvasHeight(), len(lines))
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "Choose location [S]?") {
		t.Errorf("expected full wrapped confirmDocAction notice without clipping, got:\n%s", joined)
	}
	cw := model.contentWidth()
	for i, l := range lines {
		if w := lipgloss.Width(l); w > cw {
			t.Errorf("line %d exceeds contentWidth (%d > %d): %q", i, w, cw, l)
		}
	}
}

func TestMediaOpenWithFromSavePromptAndHover(t *testing.T) {
	model := NewModel(context.Background(), &mockAdapter{})
	model.width = 100
	model.height = 30
	model.view = ViewChat
	model.activeChatID = "alice@s.whatsapp.net"
	model.activeName = "Alice"
	model.activeMsgs = []domain.Message{
		{
			ID:         "IMG_1",
			ChatID:     "alice@s.whatsapp.net",
			Sender:     "alice@s.whatsapp.net",
			SenderName: "Alice",
			Timestamp:  time.Now(),
			Type:       domain.MessageTypeImage,
			Body:       "[Image]",
		},
	}
	model.selectedMsgIdx = 0

	// 1. After previewing an image, confirmSave prompt shows 'w: open with'
	model.Update(mediaPreviewSuccessMsg{Path: "/tmp/cached_img.jpg"})
	if !model.confirmSave {
		t.Fatalf("expected confirmSave=true")
	}
	rendered := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(rendered, "w: open with") {
		t.Errorf("expected save prompt to include 'w: open with', got:\n%s", rendered)
	}

	// Pressing 'w' in confirmSave switches to promptOpenWith reusing cached path
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	if model.confirmSave || !model.promptOpenWith {
		t.Fatalf("expected confirmSave=false and promptOpenWith=true after 'w'")
	}
	if model.pendingOpenWithPath != "/tmp/cached_img.jpg" {
		t.Fatalf("expected pendingOpenWithPath to keep cached file path, got %q", model.pendingOpenWithPath)
	}
	model.openWithInput.SetValue("feh")
	_, openCmd := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if openCmd == nil {
		t.Fatalf("expected non-nil command to open cached image with custom app")
	}
	msg := openCmd()
	docMsg, ok := msg.(docDownloadedToOpenMsg)
	if !ok {
		t.Fatalf("expected docDownloadedToOpenMsg, got %T", msg)
	}
	if docMsg.Path != "/tmp/cached_img.jpg" || docMsg.Cmd != "feh" {
		t.Errorf("unexpected docDownloadedToOpenMsg: %+v", docMsg)
	}

	// 2. Pressing 'w' directly while hovering over an image in chat view
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	if !model.promptOpenWith || model.pendingDocMsg == nil || model.pendingDocMsg.ID != "IMG_1" {
		t.Fatalf("expected promptOpenWith=true with pendingDocMsg=IMG_1 when pressing 'w' on hovered image")
	}
	model.openWithInput.SetValue("imv")
	_, hoverOpenCmd := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if hoverOpenCmd == nil {
		t.Fatalf("expected non-nil command when submitting open-with for hovered image")
	}
	if model.previewStatus != "Downloading image..." {
		t.Errorf("expected previewStatus 'Downloading image...', got %q", model.previewStatus)
	}

	// 3. confirmDocAction -> 'w' must clear any stale pendingOpenWithPath
	model.pendingOpenWithPath = "/tmp/stale.jpg"
	model.confirmDocAction = true
	docMsgRef := domain.Message{ID: "DOC_1", Type: domain.MessageTypeDocument}
	model.pendingDocMsg = &docMsgRef
	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	if model.pendingOpenWithPath != "" {
		t.Errorf("expected pendingOpenWithPath cleared in confirmDocAction 'w', got %q", model.pendingOpenWithPath)
	}
}

func TestIsTerminalViewerCrossPlatform(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		{"nvim", true},
		{"/usr/bin/less -R", true},
		{"/opt/homebrew/bin/bat", true},
		{"nvim.exe", true},
		{`C:\Tools\vim.exe`, true},
		{"bat.cmd", true},
		{"feh", false},
		{"vlc.exe", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isTerminalViewer(tc.cmd); got != tc.want {
			t.Errorf("isTerminalViewer(%q) = %v, want %v", tc.cmd, got, tc.want)
		}
	}
}

func TestAltRPrivateReplyInGroup(t *testing.T) {
	adapter := &mockAdapter{}
	model := NewModel(context.Background(), adapter)
	model.width = 100
	model.height = 24
	model.view = ViewChat

	altR := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}, Alt: true}

	// 1. In a 1:1 DM chat, Alt+R reports that private reply is only for group chats
	model.activeChatID = "111@s.whatsapp.net"
	model.activeName = "Alice"
	model.activeMsgs = []domain.Message{
		{ID: "DM0", ChatID: "111@s.whatsapp.net", Sender: "111@s.whatsapp.net", SenderName: "Alice", Body: "hi", Timestamp: time.Now()},
	}
	model.selectedMsgIdx = 0
	model.updateChat(altR)
	if !strings.Contains(model.previewStatus, "group chats") || model.activeChatID != "111@s.whatsapp.net" {
		t.Fatalf("expected DM guard error and unchanged chat, got status=%q chat=%q", model.previewStatus, model.activeChatID)
	}

	// 2. In a group chat on your own message, Alt+R refuses self private reply
	groupID := "120363000111222333@g.us"
	model.activeChatID = groupID
	model.activeName = "Project Alpha"
	model.activeMsgs = []domain.Message{
		{ID: "G1", ChatID: groupID, Sender: "me", IsFromMe: true, Body: "my group msg", Timestamp: time.Now()},
		{ID: "G2", ChatID: groupID, Sender: "222:1@s.whatsapp.net", SenderName: "Bob Jones", Body: "meet at 4?", Timestamp: time.Now()},
	}
	model.unreadChats[groupID] = &UnreadChat{ChatID: groupID, Name: "Project Alpha", IsGroup: true, Messages: append([]domain.Message(nil), model.activeMsgs...)}
	model.unreadChats["222@s.whatsapp.net"] = &UnreadChat{
		ChatID:      "222@s.whatsapp.net",
		Name:        "Bob Jones",
		UnreadCount: 1,
		Messages: []domain.Message{
			{ID: "OLD_DM", ChatID: "222@s.whatsapp.net", Sender: "222@s.whatsapp.net", SenderName: "Bob Jones", Body: "earlier dm", Timestamp: time.Now().Add(-time.Minute)},
		},
	}

	model.selectedMsgIdx = 0
	model.updateChat(altR)
	if !strings.Contains(model.previewStatus, "own message") || model.activeChatID != groupID {
		t.Fatalf("expected own-message guard in group, got status=%q chat=%q", model.previewStatus, model.activeChatID)
	}

	// 3. Alt+R on Bob's group message opens Bob's DM with existing DM history & private reply bar
	model.selectedMsgIdx = 1
	model.updateChat(altR)

	if model.activeChatID != "222@s.whatsapp.net" {
		t.Fatalf("expected switch to Bob DM '222@s.whatsapp.net', got %q", model.activeChatID)
	}
	if model.activeName != "Bob Jones" {
		t.Errorf("expected activeName 'Bob Jones', got %q", model.activeName)
	}
	if model.selectedMsgIdx != -1 || !model.input.Focused() {
		t.Errorf("expected compose input focused after Alt+R (selectedMsgIdx=%d, focused=%v)", model.selectedMsgIdx, model.input.Focused())
	}
	if len(model.activeMsgs) != 1 || model.activeMsgs[0].ID != "OLD_DM" {
		t.Fatalf("expected existing DM history preloaded, got %+v", model.activeMsgs)
	}
	if model.replyToMsg == nil || model.replyToMsg.ID != "G2" || model.replyToMsg.QuotedChatID != groupID || model.replyToMsg.QuotedChatName != "Project Alpha" {
		t.Fatalf("expected private reply metadata staged, got %+v", model.replyToMsg)
	}

	view := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(view, "Replying privately to") || !strings.Contains(view, "Project Alpha") {
		t.Errorf("expected reply bar to mention private reply & group name, got:\n%s", view)
	}

	// 4. Sending message dispatches to Bob's DM with group RemoteJID and preserves group quote label
	model.input.SetValue("Sure, 4 works")
	_, sendCmd := model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if sendCmd == nil {
		t.Fatalf("expected send command on Enter")
	}
	sentResult := sendCmd()
	model.Update(sentResult)

	if adapter.lastSentChatID != "222@s.whatsapp.net" || adapter.lastQuotedID != "G2" || adapter.lastQuotedSender != "222@s.whatsapp.net" || adapter.lastQuotedRemoteJID != groupID {
		t.Fatalf("expected SendTextMessage with DM target & group RemoteJID, got chat=%q qID=%q qSender=%q qRemote=%q",
			adapter.lastSentChatID, adapter.lastQuotedID, adapter.lastQuotedSender, adapter.lastQuotedRemoteJID)
	}
	if model.replyToMsg != nil {
		t.Errorf("expected replyToMsg cleared after sending")
	}

	lastMsg := model.activeMsgs[len(model.activeMsgs)-1]
	if lastMsg.QuotedChatID != groupID || lastMsg.QuotedChatName != "Project Alpha" {
		t.Errorf("expected sent msg to retain group context, got %+v", lastMsg)
	}
	renderedAfter := strings.Join(model.renderChatView(), "\n")
	if !strings.Contains(renderedAfter, "Project Alpha: meet at 4?") {
		t.Errorf("expected sent message quote line to display group context, got:\n%s", renderedAfter)
	}
}

func TestAltMCyclesMediaInHoverModeAndWraps(t *testing.T) {
	model := NewModel(context.Background(), &mockAdapter{})
	model.width = 80
	model.height = 24
	model.view = ViewChat
	model.activeChatID = "media@s.whatsapp.net"
	model.activeName = "Media"
	ts := time.Now()
	model.activeMsgs = []domain.Message{
		{ID: "T0", ChatID: model.activeChatID, Type: domain.MessageTypeText, Body: "text 0", Timestamp: ts},
		{ID: "M1", ChatID: model.activeChatID, Type: domain.MessageTypeImage, Body: "[Image]", Timestamp: ts},
		{ID: "T2", ChatID: model.activeChatID, Type: domain.MessageTypeText, Body: "text 2", Timestamp: ts},
		{ID: "M3", ChatID: model.activeChatID, Type: domain.MessageTypeVideo, Body: "[Video]", Timestamp: ts},
		{ID: "M4", ChatID: model.activeChatID, Type: domain.MessageTypeImage, Body: "[Image]", Timestamp: ts},
	}
	model.selectedMsgIdx = -1
	model.selectedMediaIdx = 2 // latest media (M4)
	altM := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}, Alt: true}

	// 1st Alt+M from compose jumps to latest media (M4, idx 4)
	model.updateChat(altM)
	if model.selectedMsgIdx != 4 {
		t.Fatalf("expected 1st Alt+M -> idx 4 (M4), got %d", model.selectedMsgIdx)
	}
	// 2nd Alt+M in hover mode jumps to previous media (M3, idx 3)
	model.updateChat(altM)
	if model.selectedMsgIdx != 3 {
		t.Fatalf("expected 2nd Alt+M -> idx 3 (M3), got %d", model.selectedMsgIdx)
	}
	// 3rd Alt+M jumps to M1 (idx 1)
	model.updateChat(altM)
	if model.selectedMsgIdx != 1 {
		t.Fatalf("expected 3rd Alt+M -> idx 1 (M1), got %d", model.selectedMsgIdx)
	}
	// 4th Alt+M wraps back to latest media (M4, idx 4)
	model.updateChat(altM)
	if model.selectedMsgIdx != 4 {
		t.Fatalf("expected 4th Alt+M wrap -> idx 4 (M4), got %d", model.selectedMsgIdx)
	}
}

func TestHistoryLoadPreservesHoveredMessage(t *testing.T) {
	adapter := &mockAdapter{historyMessages: make(map[string][]domain.Message)}
	chatID := "hist@s.whatsapp.net"
	baseTime := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	// 15 messages total; start with latest 10 loaded in activeMsgs
	for i := 1; i <= 15; i++ {
		msgType := domain.MessageTypeText
		body := fmt.Sprintf("Msg %d", i)
		if i == 3 || i == 9 {
			msgType = domain.MessageTypeImage
			body = "[Image]"
		}
		adapter.historyMessages[chatID] = append(adapter.historyMessages[chatID], domain.Message{
			ID:        fmt.Sprintf("H%d", i),
			ChatID:    chatID,
			Timestamp: baseTime.Add(time.Duration(i) * time.Minute),
			Type:      msgType,
			Body:      body,
		})
	}

	persistTrue := true
	cfg := &config.Config{PersistChatHistory: &persistTrue}
	model := NewModel(context.Background(), adapter, cfg)
	model.view = ViewChat
	model.activeChatID = chatID
	model.activeMsgs = append([]domain.Message(nil), adapter.historyMessages[chatID][5:]...) // H6..H15 (10 msgs)
	model.selectedMsgIdx = 1                                                                 // H7 (2/10)
	model.syncSelectedMediaIdx()

	// Ctrl+U prepends H1..H5 (5 older msgs)
	m, cmd := model.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if cmd == nil {
		t.Fatalf("expected fetchHistoryCmd on Ctrl+U")
	}
	m, _ = m.Update(cmd())
	cur := m.(*Model)

	if len(cur.activeMsgs) != 15 {
		t.Fatalf("expected 15 messages, got %d", len(cur.activeMsgs))
	}
	if cur.selectedMsgIdx != 6 {
		t.Fatalf("expected selectedMsgIdx to shift 1 -> 6 (7/15), got %d", cur.selectedMsgIdx)
	}
	if cur.activeMsgs[cur.selectedMsgIdx].ID != "H7" {
		t.Fatalf("expected hovered message to remain H7, got %s", cur.activeMsgs[cur.selectedMsgIdx].ID)
	}
	if cur.selectedMediaIdx != 1 {
		t.Fatalf("expected selectedMediaIdx to remain pointing at H9 (idx 1), got %d", cur.selectedMediaIdx)
	}
	if !strings.Contains(cur.previewStatus, "Message 7/15") {
		t.Errorf("expected previewStatus to show updated count 'Message 7/15', got %q", cur.previewStatus)
	}
}

func TestShowHintsToggle(t *testing.T) {
	hintsOff := false
	hintsOn := true

	setupModel := func(cfg *config.Config) *Model {
		m := NewModel(context.Background(), &mockAdapter{}, cfg)
		m.width = 100
		m.height = 24
		m.activeChatID = "111@s.whatsapp.net"
		m.activeName = "Alice"
		m.activeMsgs = []domain.Message{
			{ID: "M1", ChatID: "111@s.whatsapp.net", Sender: "111@s.whatsapp.net", SenderName: "Alice", IsFromMe: false, Type: domain.MessageTypeImage, Body: "[Image]", Timestamp: time.Now()},
		}
		return m
	}

	// 1. Hints enabled by default (nil ShowHints & explicit true)
	for _, cfg := range []*config.Config{nil, {ShowHints: &hintsOn}} {
		m := setupModel(cfg)
		m.view = ViewUnreadList
		inbox := strings.Join(m.renderUnreadListView(), "\n")
		if !strings.Contains(inbox, "Press [n] to compose") {
			t.Errorf("expected inbox compose hint when hints enabled, got:\n%s", inbox)
		}

		m.view = ViewChat
		m.selectedMsgIdx = 0
		m.replyToMsg = &m.activeMsgs[0]
		chatView := strings.Join(m.renderChatView(), "\n")
		for _, want := range []string{"[Esc] Back", "(Esc to cancel)", "[p] Preview", "[r] Reply"} {
			if !strings.Contains(chatView, want) {
				t.Errorf("expected hint %q when hints enabled, got:\n%s", want, chatView)
			}
		}

		emojiView := strings.Join(m.renderEmojiPickerView(), "\n")
		if !strings.Contains(emojiView, "Esc to cancel") {
			t.Errorf("expected emoji picker hint when hints enabled, got:\n%s", emojiView)
		}
	}

	// 2. Hints disabled (show_hints: false) hides all hints while preserving functional bars/prompts
	mOff := setupModel(&config.Config{ShowHints: &hintsOff})

	mOff.view = ViewUnreadList
	inboxOff := strings.Join(mOff.renderUnreadListView(), "\n")
	for _, forbidden := range []string{"Press [n]", "Press [a]", "[Alt+P]", "[a/Esc]"} {
		if strings.Contains(inboxOff, forbidden) {
			t.Errorf("expected hint %q hidden in inbox when show_hints=false, got:\n%s", forbidden, inboxOff)
		}
	}

	// Chat view: compose + reply + edit + hover + scroll
	mOff.view = ViewChat
	mOff.replyToMsg = &mOff.activeMsgs[0]
	mOff.selectedMsgIdx = 0
	mOff.chatScrollOffset = 2
	chatOff := strings.Join(mOff.renderChatView(), "\n")
	for _, forbidden := range []string{"[Esc] Back", "(Esc to cancel)", "[p] Preview", "[r] Reply", "↑2", "[Alt+P]"} {
		if strings.Contains(chatOff, forbidden) {
			t.Errorf("expected hint %q hidden in chat view when show_hints=false, got:\n%s", forbidden, chatOff)
		}
	}
	if !strings.Contains(chatOff, "Replying to") {
		t.Errorf("expected functional reply bar preserved when show_hints=false, got:\n%s", chatOff)
	}

	// Edit bar preserves "Editing:" without "(Enter to save, Esc to cancel)"
	mOff.replyToMsg = nil
	mOff.editTargetMsg = &mOff.activeMsgs[0]
	editOff := strings.Join(mOff.renderChatView(), "\n")
	if strings.Contains(editOff, "Enter to save") || !strings.Contains(editOff, "Editing:") {
		t.Errorf("expected Editing bar without hint when show_hints=false, got:\n%s", editOff)
	}

	// Confirm delete prompt still renders (functional modal prompt, not passive hint)
	mOff.editTargetMsg = nil
	mOff.confirmDelete = true
	mOff.pendingDeleteMsg = &mOff.activeMsgs[0]
	delOff := strings.Join(mOff.renderChatView(), "\n")
	if !strings.Contains(delOff, "Delete message for you? (y/N)") {
		t.Errorf("expected interactive delete confirmation preserved when show_hints=false, got:\n%s", delOff)
	}

	// Emoji picker hides shortcut subtitle
	emojiOff := strings.Join(mOff.renderEmojiPickerView(), "\n")
	if strings.Contains(emojiOff, "Esc to cancel") || strings.Contains(emojiOff, "Ctrl+N/P") {
		t.Errorf("expected emoji picker hints hidden when show_hints=false, got:\n%s", emojiOff)
	}
}

func TestConfirmSaveDismissRestoresHoverStatus(t *testing.T) {
	model := NewModel(context.Background(), &mockAdapter{})
	model.width = 80
	model.height = 24
	model.view = ViewChat
	model.activeChatID = "alice@s.whatsapp.net"
	model.activeName = "Alice"
	model.activeMsgs = []domain.Message{
		{ID: "T1", ChatID: model.activeChatID, Body: "hi", Type: domain.MessageTypeText, Timestamp: time.Now()},
		{ID: "I1", ChatID: model.activeChatID, Body: "[Image]", Type: domain.MessageTypeImage, Timestamp: time.Now()},
	}
	model.selectedMsgIdx = 1
	model.previewStatus = "Message 2/2"

	model.Update(mediaPreviewSuccessMsg{Path: "/tmp/img.jpg"})
	if !model.confirmSave {
		t.Fatalf("expected confirmSave=true")
	}

	model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if model.confirmSave {
		t.Fatalf("expected confirmSave=false after 'n'")
	}
	if model.previewStatus != "Message 2/2" {
		t.Fatalf("expected previewStatus restored to 'Message 2/2', got %q", model.previewStatus)
	}
	footer := model.renderChatView()
	last := footer[len(footer)-1]
	if !strings.Contains(last, "Message 2/2") {
		t.Errorf("expected footer to show 'Message 2/2', got %q", last)
	}
	if strings.Contains(last, "[j/k] Msg") || strings.Contains(last, "[PgUp/PgDn]") {
		t.Errorf("expected no verbose hint dump after dismissing save prompt, got %q", last)
	}
}

func TestSentMessageHoverHintsPersistWhenScrolledUp(t *testing.T) {
	model := NewModel(context.Background(), &mockAdapter{})
	model.width = 80
	model.height = 24
	model.view = ViewChat
	model.activeChatID = "alice@s.whatsapp.net"
	model.activeName = "Alice"
	ts := time.Now()
	for i := 0; i < 30; i++ {
		model.activeMsgs = append(model.activeMsgs, domain.Message{
			ID:        fmt.Sprintf("M%d", i),
			ChatID:    model.activeChatID,
			Sender:    "me",
			IsFromMe:  true,
			Timestamp: ts,
			Type:      domain.MessageTypeText,
			Body:      fmt.Sprintf("My sent message %d with link https://example.com", i),
		})
	}
	model.selectedMsgIdx = 12
	model.chatScrollOffset = 20
	model.previewStatus = "Message 13/30"

	lines := model.renderChatView()
	if len(lines) > model.maxCanvasHeight() {
		t.Fatalf("expected rendered lines (%d) <= maxCanvasHeight (%d)", len(lines), model.maxCanvasHeight())
	}
	joined := strings.Join(lines[len(lines)-3:], "\n")
	for _, want := range []string{"[r] Reply", "[e] Edit", "[y] Copy", "[l] Link", "[i] Info", "[d/D] Del", "Message 13/30"} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected %q to stay visible when hovering scrolled-up sent message, got:\n%s", want, joined)
		}
	}
	cw := model.contentWidth()
	for i, l := range lines {
		if w := lipgloss.Width(l); w > cw {
			t.Errorf("line %d exceeds contentWidth (%d > %d): %q", i, w, cw, l)
		}
	}
}
