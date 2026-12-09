package messages

import (
	"testing"
)

func TestGetChatIdsSortOrder(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()

	db.AddChat(Chat{Id: "alice@s.whatsapp.net", Name: "Alice", LastMessage: 1000})
	db.AddChat(Chat{Id: "bob@s.whatsapp.net", Name: "Bob", LastMessage: 3000})
	db.AddChat(Chat{Id: "charlie@s.whatsapp.net", Name: "Charlie", LastMessage: 2000})
	db.AddChat(Chat{Id: "nobody@s.whatsapp.net", Name: "Nobody", LastMessage: 0})
	db.AddChat(Chat{Id: "empty@s.whatsapp.net", Name: "Empty Contact", LastMessage: 0})
	db.AddChat(Chat{Id: "group1@g.us", Name: "Work Group", LastMessage: 2500, IsGroup: true})
	db.AddChat(Chat{Id: "group2@g.us", Name: "Old Group", LastMessage: 0, IsGroup: true})
	db.AddChat(Chat{Id: "recent@s.whatsapp.net", Name: "Recent Chat", LastMessage: 5000, Unread: 3})

	chats := db.GetChatIds()

	t.Logf("Got %d chats:", len(chats))
	for i, c := range chats {
		t.Logf("  %d. %s (LastMessage=%d, Unread=%d)", i+1, c.Name, c.LastMessage, c.Unread)
	}

	if len(chats) != 6 {
		t.Fatalf("Expected 6 chats (excluding 2 bare contacts with LastMessage=0), got %d", len(chats))
	}

	expected := []string{"Recent Chat", "Bob", "Work Group", "Charlie", "Alice", "Old Group"}
	for i, name := range expected {
		if chats[i].Name != name {
			t.Errorf("Position %d: expected %q, got %q", i+1, name, chats[i].Name)
		}
	}
}

func TestMessageReactionsReplaceAndRemovePerSender(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	db.AddMessage(Message{Id: "m1", ChatId: "chat@s.whatsapp.net", Text: "hello", Kind: MessageKindText}, false)

	if _, changed := db.ApplyMessageReaction("m1", "alice:12@s.whatsapp.net", "👍"); !changed {
		t.Fatal("first reaction should change the target message")
	}
	updated, changed := db.ApplyMessageReaction("m1", "alice@s.whatsapp.net", "❤️")
	if !changed || len(updated.Reactions) != 1 || updated.Reactions[0].Emoji != "❤️" {
		t.Fatalf("same sender should replace their prior reaction: %#v", updated.Reactions)
	}
	updated, changed = db.ApplyMessageReaction("m1", "alice@s.whatsapp.net", "")
	if !changed || len(updated.Reactions) != 0 {
		t.Fatalf("empty emoji should remove the sender's reaction: %#v", updated.Reactions)
	}
	if _, changed = db.ApplyMessageReaction("missing", "alice@s.whatsapp.net", "👍"); changed {
		t.Fatal("reaction for an unknown target must not report a visible change")
	}
}

func TestSetMessageReactionsUsesAuthoritativeSnapshot(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	db.AddMessage(Message{Id: "m1", ChatId: "chat@s.whatsapp.net", Text: "hello", Kind: MessageKindText}, false)

	reactions := []MessageReaction{
		{SenderId: "bob@s.whatsapp.net", Emoji: "👍"},
		{SenderId: "alice@s.whatsapp.net", Emoji: "👍"},
		{SenderId: "alice:9@s.whatsapp.net", Emoji: "😂"},
	}
	if !db.SetMessageReactions("m1", reactions) {
		t.Fatal("history reactions should update the message")
	}
	msg, _ := db.GetMessage("m1")
	if len(msg.Reactions) != 2 || msg.Reactions[0].SenderId != "alice@s.whatsapp.net" || msg.Reactions[0].Emoji != "😂" {
		t.Fatalf("reactions should be canonicalized and deduplicated: %#v", msg.Reactions)
	}
	if !db.SetMessageReactions("m1", nil) {
		t.Fatal("an empty authoritative snapshot should clear old reactions")
	}
}

func TestGetChatIdsKeepsUnreadZeroTimestamp(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()

	db.AddChat(Chat{Id: "unread@s.whatsapp.net", Name: "Unread Contact", LastMessage: 0, Unread: 2})
	db.AddChat(Chat{Id: "empty@s.whatsapp.net", Name: "Empty Contact", LastMessage: 0})

	chats := db.GetChatIds()
	if len(chats) != 1 {
		t.Fatalf("Expected 1 chat (only the one with unreads), got %d", len(chats))
	}
	if chats[0].Name != "Unread Contact" {
		t.Errorf("Expected 'Unread Contact', got %q", chats[0].Name)
	}
}

func TestGetChatIdsKeepsChatWithMessages(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()

	db.AddChat(Chat{Id: "withmsg@s.whatsapp.net", Name: "Has Messages", LastMessage: 0})
	db.AddMessage(Message{
		Id:        "msg1",
		ChatId:    "withmsg@s.whatsapp.net",
		Timestamp: 1234,
		Text:      "hello",
		Kind:      MessageKindText,
	}, false)

	db.AddChat(Chat{Id: "empty@s.whatsapp.net", Name: "No Messages", LastMessage: 0})

	chats := db.GetChatIds()
	if len(chats) != 1 {
		t.Fatalf("Expected 1 chat (only the one with messages), got %d", len(chats))
	}
	if chats[0].Name != "Has Messages" {
		t.Errorf("Expected 'Has Messages', got %q", chats[0].Name)
	}
}

// Unread-count convergence: these guard against the ratchets that made
// counts drift ever-upward and diverge from the phone.

func unreadOf(t *testing.T, db *MessageDatabase, chatID string) int {
	t.Helper()
	for _, c := range db.GetChatIds() {
		if c.Id == chatID {
			return c.Unread
		}
	}
	t.Fatalf("chat %s not in list", chatID)
	return -1
}

func TestAddMessageDoesNotDoubleCountRedelivery(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()

	msg := Message{Id: "m1", ChatId: "a@s.whatsapp.net", ContactName: "A", Timestamp: 100, Text: "hi", Kind: MessageKindText}
	db.AddMessage(msg, true)
	db.AddMessage(msg, true) // offline-sync / cache-reload redelivery

	if got := unreadOf(t, db, "a@s.whatsapp.net"); got != 1 {
		t.Errorf("expected unread 1 after redelivery, got %d", got)
	}
}

func TestAddMessageUpgradesCachedPhoneLabel(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	chatID := "group@g.us"

	db.AddMessage(Message{
		Id:           "m1",
		ChatId:       chatID,
		SenderId:     "15551234567:25@s.whatsapp.net",
		ContactId:    "15551234567:25@s.whatsapp.net",
		ContactName:  "15551234567:25",
		ContactShort: "15551234567:25",
		Timestamp:    100,
		Text:         "hello",
		Kind:         MessageKindText,
	}, false)

	db.AddMessage(Message{
		Id:           "m1",
		ChatId:       chatID,
		SenderId:     "15551234567@s.whatsapp.net",
		ContactId:    "15551234567@s.whatsapp.net",
		ContactName:  "Alex Example",
		ContactShort: "Alex Example",
		Timestamp:    100,
		Text:         "hello",
		Kind:         MessageKindText,
	}, false)

	msg, ok := db.GetMessage("m1")
	if !ok {
		t.Fatal("expected message")
	}
	if msg.ContactId != "15551234567@s.whatsapp.net" || msg.SenderId != "15551234567@s.whatsapp.net" {
		t.Fatalf("expected canonical ids, got contact=%q sender=%q", msg.ContactId, msg.SenderId)
	}
	if msg.ContactName != "Alex Example" || msg.ContactShort != "Alex Example" {
		t.Fatalf("expected richer contact label, got name=%q short=%q", msg.ContactName, msg.ContactShort)
	}
	if got := db.GetIdName(msg.ContactId); got != "Alex Example" {
		t.Fatalf("expected upgraded contact cache, got %q", got)
	}
}

func TestParticipantPushNameAppliesAcrossDeviceJIDs(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	chatID := "group@g.us"

	// WhatsApp supplied the participant's push name on one message.
	db.AddMessage(Message{
		Id:           "named",
		ChatId:       chatID,
		SenderId:     "15054599691@s.whatsapp.net",
		ContactId:    "15054599691@s.whatsapp.net",
		ContactName:  "Mark Harris",
		ContactShort: "Mark Harris",
		Timestamp:    100,
		Text:         "first",
		Kind:         MessageKindText,
	}, false)

	// A later linked-device message omitted the push name and carried an AD
	// JID. It must still resolve to the already-known participant name.
	db.AddMessage(Message{
		Id:           "device",
		ChatId:       chatID,
		SenderId:     "15054599691:25@s.whatsapp.net",
		ContactId:    "15054599691:25@s.whatsapp.net",
		ContactName:  "15054599691:25",
		ContactShort: "15054599691:25",
		Timestamp:    200,
		Text:         "second",
		Kind:         MessageKindText,
	}, false)

	msgs := db.GetMessages(chatID)
	if len(msgs) != 2 {
		t.Fatalf("expected two messages, got %d", len(msgs))
	}
	got := msgs[1]
	if got.SenderId != "15054599691@s.whatsapp.net" || got.ContactId != "15054599691@s.whatsapp.net" {
		t.Fatalf("expected canonical participant ids, got sender=%q contact=%q", got.SenderId, got.ContactId)
	}
	if got.ContactName != "Mark Harris" || got.ContactShort != "Mark Harris" {
		t.Fatalf("expected shared push name, got name=%q short=%q", got.ContactName, got.ContactShort)
	}
}

func TestLaterPushNameRepairsEarlierParticipantMessagesOnRead(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	chatID := "group@g.us"

	db.AddMessage(Message{
		Id: "fallback", ChatId: chatID,
		SenderId: "15054599691:25@s.whatsapp.net", ContactId: "15054599691:25@s.whatsapp.net",
		ContactName: "15054599691:25", ContactShort: "15054599691:25",
		Timestamp: 100, Text: "first", Kind: MessageKindText,
	}, false)
	db.AddMessage(Message{
		Id: "named", ChatId: chatID,
		SenderId: "15054599691@s.whatsapp.net", ContactId: "15054599691@s.whatsapp.net",
		ContactName: "Mark Harris", ContactShort: "Mark Harris",
		Timestamp: 200, Text: "second", Kind: MessageKindText,
	}, false)

	msgs := db.GetMessages(chatID)
	if msgs[0].ContactName != "Mark Harris" || msgs[0].ContactShort != "Mark Harris" {
		t.Fatalf("expected later push name to repair earlier row, got name=%q short=%q", msgs[0].ContactName, msgs[0].ContactShort)
	}
}

func TestRecomputeUnreadCountsIsAuthoritativeWithMessages(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()

	// Chat cache seeded an inflated counter (the pre-fix doubling), but the
	// message flags say only one message is unread.
	db.AddChat(Chat{Id: "a@s.whatsapp.net", Name: "A", LastMessage: 100, Unread: 40})
	db.AddMessage(Message{Id: "m1", ChatId: "a@s.whatsapp.net", Timestamp: 100, Text: "hi", Kind: MessageKindText}, true)
	db.AddMessage(Message{Id: "m2", ChatId: "a@s.whatsapp.net", Timestamp: 101, Text: "yo", Kind: MessageKindText}, false)

	// A chat with a cached count but no stored messages keeps its counter.
	db.AddChat(Chat{Id: "b@s.whatsapp.net", Name: "B", LastMessage: 100, Unread: 2})

	db.RecomputeUnreadCounts()

	if got := unreadOf(t, db, "a@s.whatsapp.net"); got != 1 {
		t.Errorf("expected flags to override cached counter (1), got %d", got)
	}
	if got := unreadOf(t, db, "b@s.whatsapp.net"); got != 2 {
		t.Errorf("expected message-less chat to keep cached counter (2), got %d", got)
	}
}

func TestMarkChatReadUpToRespectsCutoff(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()

	chat := "a@s.whatsapp.net"
	db.AddMessage(Message{Id: "old", ChatId: chat, ContactName: "A", Timestamp: 100, Text: "old", Kind: MessageKindText}, true)
	db.AddMessage(Message{Id: "new", ChatId: chat, ContactName: "A", Timestamp: 200, Text: "new", Kind: MessageKindText}, true)

	// Phone read the chat at t=150: the old message clears, the new stays.
	db.MarkChatReadUpTo(chat, 150)

	if got := unreadOf(t, db, chat); got != 1 {
		t.Errorf("expected 1 unread after cutoff clear, got %d", got)
	}
	if msg, _ := db.GetMessage("old"); msg.Unread {
		t.Error("old message should have been cleared")
	}
	if msg, _ := db.GetMessage("new"); !msg.Unread {
		t.Error("new message should still be unread")
	}

	// Cutoff 0 = clear everything, and the counter may go DOWN.
	db.MarkChatReadUpTo(chat, 0)
	if got := unreadOf(t, db, chat); got != 0 {
		t.Errorf("expected 0 unread after full clear, got %d", got)
	}
}

func TestMarkChatReadUpToLowersPhantomCounter(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()

	// Poisoned cache: big counter, no message flags to back it.
	db.AddChat(Chat{Id: "a@s.whatsapp.net", Name: "A", LastMessage: 100, Unread: 99})

	db.MarkChatReadUpTo("a@s.whatsapp.net", 0)

	if got := unreadOf(t, db, "a@s.whatsapp.net"); got != 0 {
		t.Errorf("expected phantom counter cleared to 0, got %d", got)
	}
}

func TestAuthoritativeUnreadZeroClearsCachedState(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()

	chat := "a@s.whatsapp.net"
	db.AddMessage(Message{Id: "m1", ChatId: chat, ContactName: "A", Timestamp: 100, Text: "hi", Kind: MessageKindText}, true)
	if got := unreadOf(t, db, chat); got != 1 {
		t.Fatalf("expected unread fixture to start at 1, got %d", got)
	}

	// An on-demand history response from the primary phone with unread=0
	// must lower both the chat count and cached message flags. This is the
	// convergence path for reads performed while the desktop was offline.
	db.UpdateChatUnread(chat, 0)

	if got := unreadOf(t, db, chat); got != 0 {
		t.Errorf("expected authoritative zero to clear chat count, got %d", got)
	}
	if msg, _ := db.GetMessage("m1"); msg.Unread {
		t.Error("expected authoritative zero to clear cached message flag")
	}
}

func TestGetChatIdsFiltersNewsletters(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()

	db.AddChat(Chat{Id: "12036@newsletter", Name: "Channel", LastMessage: 100, Unread: 500})
	db.AddChat(Chat{Id: "a@s.whatsapp.net", Name: "A", LastMessage: 100})

	chats := db.GetChatIds()
	if len(chats) != 1 || chats[0].Id != "a@s.whatsapp.net" {
		t.Errorf("expected newsletter filtered out, got %v", chats)
	}
}

func TestPruneStaleUnread(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()

	chat := "a@s.whatsapp.net"
	db.AddMessage(Message{Id: "ancient", ChatId: chat, ContactName: "A", Timestamp: 100, Text: "old", Kind: MessageKindText}, true)
	db.AddMessage(Message{Id: "fresh", ChatId: chat, ContactName: "A", Timestamp: 900, Text: "new", Kind: MessageKindText}, true)
	// Phantom counter on a chat whose last activity predates the horizon.
	db.AddChat(Chat{Id: "dead@s.whatsapp.net", Name: "Dead", LastMessage: 50, Unread: 77})
	// Phantom counter on a still-active chat is left for receipts to resolve.
	db.AddChat(Chat{Id: "live@s.whatsapp.net", Name: "Live", LastMessage: 950, Unread: 3})

	db.PruneStaleUnread(500)
	db.RecomputeUnreadCounts()

	if got := unreadOf(t, db, chat); got != 1 {
		t.Errorf("expected only the fresh message to stay unread, got %d", got)
	}
	if msg, _ := db.GetMessage("ancient"); msg.Unread {
		t.Error("ancient message should have been pruned")
	}
	if got := unreadOf(t, db, "dead@s.whatsapp.net"); got != 0 {
		t.Errorf("expected stale phantom counter zeroed, got %d", got)
	}
	if got := unreadOf(t, db, "live@s.whatsapp.net"); got != 3 {
		t.Errorf("expected active chat counter kept, got %d", got)
	}
}

func chatName(db *MessageDatabase, id string) string {
	db.chatLock.RLock()
	defer db.chatLock.RUnlock()
	return db.chats[id].Name
}

func TestRepairChatNamesPrefersSavedContactAndClearsOwnName(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	saved := "50688717934@s.whatsapp.net"
	unsaved := "50685834946@s.whatsapp.net"
	namedAnton := "15550000000@s.whatsapp.net"
	self := "16467338252@s.whatsapp.net"
	for _, id := range []string{saved, unsaved, namedAnton, self} {
		db.AddChat(Chat{Id: id, Name: "Anton"})
	}
	// Learned from our own cached outgoing message by older builds.
	db.AddContact(Contact{Id: unsaved, Name: "Anton", Short: "Anton"})
	db.AddSavedContact(Contact{Id: saved, Name: "Jose Andrey Topographer ESM", Short: "Jose Andrey"})
	db.AddSavedContact(Contact{Id: namedAnton, Name: "Anton"})

	if !db.RepairChatNames(self, "Anton") {
		t.Fatal("expected repair to report changes")
	}
	if got := chatName(db, saved); got != "Jose Andrey Topographer ESM" {
		t.Fatalf("saved contact chat: got %q", got)
	}
	if got := chatName(db, unsaved); got != "50685834946" {
		t.Fatalf("unsaved chat should fall back to number, got %q", got)
	}
	if got := db.GetIdName(unsaved); got != "50685834946" {
		t.Fatalf("poisoned contact label should be cleared, got %q", got)
	}
	if got := chatName(db, namedAnton); got != "Anton" {
		t.Fatalf("address-book contact really named Anton must stay, got %q", got)
	}
	if got := chatName(db, self); got != "Anton" {
		t.Fatalf("self chat must keep our name, got %q", got)
	}
}

func TestDirectChatTitleUpgradesFromIncomingNameOnly(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	chatID := "50688717934@s.whatsapp.net"
	db.AddMessage(Message{Id: "m1", ChatId: chatID, ContactId: chatID, ContactName: "50688717934", FromMe: true, Timestamp: 1}, false)
	db.AddMessage(Message{Id: "m2", ChatId: chatID, ContactId: chatID, ContactName: "Anton", FromMe: true, Timestamp: 2}, false)
	if got := chatName(db, chatID); got != "50688717934" {
		t.Fatalf("outgoing message must not relabel the chat, got %q", got)
	}

	db.AddMessage(Message{Id: "m3", ChatId: chatID, ContactId: chatID, ContactName: "Jose Andrey", Timestamp: 3}, false)
	if got := chatName(db, chatID); got != "Jose Andrey" {
		t.Fatalf("incoming name should replace a phone-number title, got %q", got)
	}
}

func TestGetChatIdsAttachesNewestPreviewAndMuted(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	db.AddMessage(Message{Id: "m1", ChatId: "alice@s.whatsapp.net", Timestamp: 100, Text: "older"}, false)
	db.AddMessage(Message{Id: "m2", ChatId: "alice@s.whatsapp.net", Timestamp: 200, Text: "newer", FromMe: true, Status: MessageStatusRead}, false)
	db.AddChat(Chat{Id: "group@g.us", Name: "Quiet group", IsGroup: true, LastMessage: 50})
	db.SetMutedLookup(func(chatID string) bool { return chatID == "group@g.us" })

	byID := map[string]Chat{}
	for _, c := range db.GetChatIds() {
		byID[c.Id] = c
	}
	alice := byID["alice@s.whatsapp.net"]
	if alice.Preview == nil || alice.Preview.Id != "m2" || alice.Preview.Status != MessageStatusRead {
		t.Fatalf("alice preview = %+v, want newest message m2 with read status", alice.Preview)
	}
	if alice.Muted {
		t.Fatalf("alice should not be muted")
	}
	group := byID["group@g.us"]
	if group.Preview != nil {
		t.Fatalf("group with no messages should have no preview, got %+v", group.Preview)
	}
	if !group.Muted {
		t.Fatalf("group should be muted")
	}
}
