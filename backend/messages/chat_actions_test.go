package messages

import (
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
)

func TestClearChatMessagesKeepsMessagesNewerThanRange(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	chat := "alice@s.whatsapp.net"
	db.AddMessage(Message{Id: "old", ChatId: chat, Timestamp: 100, Unread: true}, true)
	db.AddMessage(Message{Id: "new", ChatId: chat, Timestamp: 300, Unread: true}, true)

	if removed := db.ClearChatMessages(chat, 200); removed != 1 {
		t.Fatalf("removed %d, want 1", removed)
	}
	if msgs := db.GetMessages(chat); len(msgs) != 1 || msgs[0].Id != "new" {
		t.Fatalf("remaining = %+v, want only the newer message", msgs)
	}
	if _, ok := db.GetMessage("old"); ok {
		t.Fatalf("cleared message still indexed by id")
	}
	if c, _ := db.GetChat(chat); c.Unread != 1 {
		t.Fatalf("unread = %d, want 1", c.Unread)
	}

	if removed := db.ClearChatMessages(chat, 0); removed != 1 || len(db.GetMessages(chat)) != 0 {
		t.Fatalf("clear with no range should remove everything")
	}
	if _, ok := db.GetChat(chat); !ok {
		t.Fatalf("clear must keep the chat")
	}
}

func TestDeleteChatRemovesChatUnlessNewerMessagesArrived(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	db.AddMessage(Message{Id: "a1", ChatId: "a@s.whatsapp.net", Timestamp: 100}, false)
	db.AddMessage(Message{Id: "b1", ChatId: "b@s.whatsapp.net", Timestamp: 100}, false)
	db.AddMessage(Message{Id: "b2", ChatId: "b@s.whatsapp.net", Timestamp: 500}, false)

	if !db.DeleteChat("a@s.whatsapp.net", 100) {
		t.Fatalf("chat a should be deleted")
	}
	if _, ok := db.GetChat("a@s.whatsapp.net"); ok {
		t.Fatalf("chat a still present")
	}
	if db.DeleteChat("b@s.whatsapp.net", 100) {
		t.Fatalf("chat b has a newer message and must survive")
	}
	if msgs := db.GetMessages("b@s.whatsapp.net"); len(msgs) != 1 || msgs[0].Id != "b2" {
		t.Fatalf("chat b messages = %+v", msgs)
	}
}

func TestBuildClearChatUsesClearChatIndex(t *testing.T) {
	jid := types.NewJID("15551234567", types.DefaultUserServer)
	patch := buildClearChat(jid, time.Unix(1000, 0), nil)
	m := patch.Mutations[0]
	if strings.Join(m.Index, ",") != appstate.IndexClearChat+","+jid.String()+",1,0" {
		t.Fatalf("index = %v", m.Index)
	}
	if m.Value.GetClearChatAction().GetMessageRange().GetLastMessageTimestamp() != 1000 {
		t.Fatalf("clear action range = %+v", m.Value.GetClearChatAction())
	}
	if m.Value.GetDeleteChatAction() != nil {
		t.Fatalf("delete action must not be set")
	}
}

func TestExportLineUsesWhatsAppFormat(t *testing.T) {
	ts := time.Date(2026, 12, 9, 7, 48, 20, 0, time.Local)
	text := exportLine(Message{Timestamp: uint64(ts.Unix()), ContactName: "Merlin", Text: "Hola"}, "Anton")
	if text != "[12/9/26, 7:48:20 AM] Merlin: Hola" {
		t.Fatalf("got %q", text)
	}
	mine := exportLine(Message{Timestamp: uint64(ts.Unix()), FromMe: true, Kind: MessageKindImage, Text: "[IMAGE] look"}, "Anton")
	if mine != "[12/9/26, 7:48:20 AM] Anton: image omitted\nlook" {
		t.Fatalf("got %q", mine)
	}
	if got := exportText(Message{Kind: MessageKindAudio, Text: "[AUDIO 0:18]"}); got != "audio omitted" {
		t.Fatalf("audio = %q", got)
	}
}

func TestBlocklistCache(t *testing.T) {
	var b blocklist
	b.set("a@s.whatsapp.net", true)
	if !b.contains("a@s.whatsapp.net") {
		t.Fatalf("a should be blocked")
	}
	b.replace([]string{"b@s.whatsapp.net"})
	if b.contains("a@s.whatsapp.net") || !b.contains("b@s.whatsapp.net") {
		t.Fatalf("replace should swap the whole list")
	}
	b.set("b@s.whatsapp.net", false)
	if b.contains("b@s.whatsapp.net") {
		t.Fatalf("b should be unblocked")
	}
}
