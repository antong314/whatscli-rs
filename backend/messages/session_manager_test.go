package messages

import (
	"crypto/sha256"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/antong314/whatscli-rs/backend/config"
	"github.com/antong314/whatscli-rs/backend/translate"
	waProto "go.mau.fi/whatsmeow/binary/proto"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestContactForMessageUsesPushNameForUnsavedGroupSender(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	sender := types.NewADJID("15551234567", 0, 25)

	id, name, short := eh.contactForMessage(types.MessageInfo{
		MessageSource: types.MessageSource{Sender: sender, IsGroup: true},
		PushName:      " Alex Example ",
	})

	if id != "15551234567@s.whatsapp.net" {
		t.Fatalf("expected canonical sender id, got %q", id)
	}
	if name != "Alex Example" || short != "Alex Example" {
		t.Fatalf("expected push name for unsaved participant, got name=%q short=%q", name, short)
	}
}

func TestContactForMessageKeepsSavedNameAheadOfPushName(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	id := "15551234567@s.whatsapp.net"
	db.AddContact(Contact{Id: id, Name: "Saved Alex", Short: "Alex"})
	eh := &eventHandler{sm: &SessionManager{db: db}}

	_, name, short := eh.contactForMessage(types.MessageInfo{
		MessageSource: types.MessageSource{
			Sender:  types.NewJID("15551234567", types.DefaultUserServer),
			IsGroup: true,
		},
		PushName: "Alex Example",
	})

	if name != "Saved Alex" || short != "Alex" {
		t.Fatalf("saved contact must win, got name=%q short=%q", name, short)
	}
}

func TestMessageScreensEqualIgnoresRawMessagePointer(t *testing.T) {
	a := []Message{{Id: "m1", ChatId: "chat", Text: "hello", Kind: MessageKindText, RawMessage: &waProto.Message{}}}
	b := []Message{{Id: "m1", ChatId: "chat", Text: "hello", Kind: MessageKindText, RawMessage: &waProto.Message{}}}

	if !messageScreensEqual(a, b) {
		t.Fatal("backend-only raw message pointers must not cause a GUI refresh")
	}
	b[0].ContactName = "New push name"
	if messageScreensEqual(a, b) {
		t.Fatal("a visible sender-name upgrade must refresh the open thread")
	}
	b[0].ContactName = a[0].ContactName
	b[0].Reactions = []MessageReaction{{SenderId: "alice@s.whatsapp.net", Emoji: "👍"}}
	if messageScreensEqual(a, b) {
		t.Fatal("a visible reaction change must refresh the open thread")
	}
}

func TestOnDemandZeroDoesNotClearUnreadBadge(t *testing.T) {
	if _, usable := usableOnDemandUnreadCount(0, false); usable {
		t.Fatal("on-demand history reports a meaningless zero that must not clear local unread state")
	}
	if count, usable := usableOnDemandUnreadCount(10, false); !usable || count != 10 {
		t.Fatalf("positive phone count should be applied, got count=%d usable=%t", count, usable)
	}
	if count, usable := usableOnDemandUnreadCount(0, true); !usable || count != 1 {
		t.Fatalf("manual mark-unread should map to one, got count=%d usable=%t", count, usable)
	}
}

func TestHistoryReactionsResolvesAuthors(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	chat := types.NewJID("15551234567", types.DefaultUserServer)
	items := []*waWeb.Reaction{
		{Key: &waCommon.MessageKey{FromMe: proto.Bool(true)}, Text: proto.String("👍")},
		{Key: &waCommon.MessageKey{Participant: proto.String("15557654321:4@s.whatsapp.net")}, Text: proto.String("❤️")},
	}

	reactions := eh.historyReactions(items, chat)
	if len(reactions) != 2 {
		t.Fatalf("expected two reactions, got %#v", reactions)
	}
	if reactions[0].SenderId != "15557654321@s.whatsapp.net" || reactions[1].SenderId != "me" {
		t.Fatalf("expected canonical participant and own identity, got %#v", reactions)
	}
}

func TestStandaloneHistoryReactionResolvesTargetAndAuthor(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	evt := &events.Message{
		Info: types.MessageInfo{MessageSource: types.MessageSource{
			Sender:   types.NewADJID("15557654321", 0, 4),
			IsFromMe: true,
		}},
		Message: &waProto.Message{ReactionMessage: &waProto.ReactionMessage{
			Key:  &waCommon.MessageKey{ID: proto.String("target-message")},
			Text: proto.String("🙋"),
		}},
	}

	update, ok := eh.reactionUpdateFromEvent(evt)
	if !ok {
		t.Fatal("standalone reaction must be recognized")
	}
	if update.targetID != "target-message" || update.senderID != "me" || update.emoji != "🙋" {
		t.Fatalf("unexpected normalized reaction: %#v", update)
	}
}

func TestPendingReactionAppliesAfterTargetArrives(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	sm := &SessionManager{
		db:               db,
		pendingReactions: make(map[string]map[string]messageReactionUpdate),
	}

	sm.queuePendingReaction(messageReactionUpdate{
		targetID: "target-message",
		senderID: "me",
		emoji:    "🙋",
	})
	if _, found := sm.applyPendingReactionsFor("target-message"); found {
		t.Fatal("reaction must remain pending while its target is missing")
	}

	db.AddMessage(Message{Id: "target-message", ChatId: "group@g.us", Text: "Who's in?"}, false)
	msg, found := sm.applyPendingReactionsFor("target-message")
	if !found {
		t.Fatal("expected pending reaction to apply once the target exists")
	}
	if len(msg.Reactions) != 1 || msg.Reactions[0].SenderId != "me" || msg.Reactions[0].Emoji != "🙋" {
		t.Fatalf("unexpected reactions after replay: %#v", msg.Reactions)
	}
}

func TestPendingReactionKeepsLatestSenderValue(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	sm := &SessionManager{
		db:               db,
		pendingReactions: make(map[string]map[string]messageReactionUpdate),
	}
	sm.queuePendingReaction(messageReactionUpdate{targetID: "target", senderID: "me", emoji: "👍"})
	sm.queuePendingReaction(messageReactionUpdate{targetID: "target", senderID: "me", emoji: "🙋"})
	db.AddMessage(Message{Id: "target", ChatId: "group@g.us"}, false)

	msg, found := sm.applyPendingReactionsFor("target")
	if !found || len(msg.Reactions) != 1 || msg.Reactions[0].Emoji != "🙋" {
		t.Fatalf("expected only the latest pending reaction, got %#v", msg.Reactions)
	}
}

func TestSourceWebMessageReactionsRefreshNewestMessage(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	db.AddMessage(Message{Id: "newest", ChatId: "group@g.us", Text: "Who's in?"}, false)
	eh := &eventHandler{sm: &SessionManager{db: db}}
	evt := &events.Message{
		Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: types.NewJID("group", types.GroupServer)}},
		SourceWebMsg: &waWeb.WebMessageInfo{Reactions: []*waWeb.Reaction{
			{Key: &waCommon.MessageKey{FromMe: proto.Bool(true)}, Text: proto.String("🙋")},
			{Key: &waCommon.MessageKey{Participant: proto.String("15557654321@s.whatsapp.net")}, Text: proto.String("🙋")},
		}},
	}

	msg, found := eh.applySourceReactions(evt, "newest")
	if !found || len(msg.Reactions) != 2 {
		t.Fatalf("expected newest-message reactions from source metadata, got %#v", msg.Reactions)
	}
}

func TestPollCreationIncludesHistoryVoteTotals(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	poll := &waProto.PollCreationMessage{
		Name: proto.String("How many push-ups?"),
		Options: []*waProto.PollCreationMessage_Option{
			{OptionName: proto.String("5")},
			{OptionName: proto.String("10")},
		},
		SelectableOptionsCount: proto.Uint32(1),
	}
	selected := sha256.Sum256([]byte("10"))
	updates := []*waWeb.PollUpdate{
		{
			PollUpdateMessageKey: &waCommon.MessageKey{Participant: proto.String("15557654321@s.whatsapp.net")},
			Vote:                 &waProto.PollVoteMessage{SelectedOptions: [][]byte{selected[:]}},
			ServerTimestampMS:    proto.Int64(1),
		},
		{
			PollUpdateMessageKey: &waCommon.MessageKey{FromMe: proto.Bool(true)},
			Vote:                 &waProto.PollVoteMessage{SelectedOptions: [][]byte{selected[:]}},
			ServerTimestampMS:    proto.Int64(2),
		},
	}

	msg, ok := eh.messageFromInfo(types.MessageInfo{
		MessageSource: types.MessageSource{Chat: types.NewJID("group", types.GroupServer)},
		ID:            "poll-id",
	}, &waProto.Message{PollCreationMessageV3: poll})
	if !ok || msg.Kind != MessageKindPoll || msg.Text != "How many push-ups?" {
		t.Fatalf("poll creation was not normalized: %#v", msg)
	}
	msg.PollOptions = pollOptionsFromHistory(poll, updates)
	if len(msg.PollOptions) != 2 || msg.PollOptions[1].Votes != 2 || !msg.PollOptions[1].Selected {
		t.Fatalf("unexpected poll totals: %#v", msg.PollOptions)
	}
}

func TestDocumentMessageIncludesPreviewMetadata(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	msg, ok := eh.messageFromInfo(types.MessageInfo{
		MessageSource: types.MessageSource{Chat: types.NewJID("15551234567", types.DefaultUserServer)},
		ID:            "document-id",
	}, &waProto.Message{DocumentMessage: &waProto.DocumentMessage{
		Mimetype:   proto.String("application/pdf"),
		FileName:   proto.String("form.pdf"),
		FileLength: proto.Uint64(851_968),
		PageCount:  proto.Uint32(5),
	}})
	if !ok || msg.Kind != MessageKindDocument {
		t.Fatalf("document was not normalized: %#v", msg)
	}
	if msg.FileSize != 851_968 || msg.PageCount != 5 {
		t.Fatalf("document metadata was lost: %#v", msg)
	}
}

func TestChatScreensEqualDetectsVisibleChanges(t *testing.T) {
	a := []Chat{{Id: "chat", Name: "Alice", Unread: 1, LastMessage: 100}}
	b := append([]Chat(nil), a...)
	if !chatScreensEqual(a, b) {
		t.Fatal("identical chat snapshots should be suppressed")
	}
	b[0].Unread = 0
	if chatScreensEqual(a, b) {
		t.Fatal("an unread-count change must refresh the chat list")
	}
}

func TestTranslatableMessageTextExtractsMediaCaptions(t *testing.T) {
	tests := []struct {
		name string
		msg  Message
		want string
	}{
		{
			name: "image caption",
			msg:  Message{Kind: MessageKindImage, Text: "[IMAGE] Ese grifo ya está instalado"},
			want: "Ese grifo ya está instalado",
		},
		{
			name: "captionless image",
			msg:  Message{Kind: MessageKindImage, Text: "[IMAGE]"},
			want: "",
		},
		{
			name: "video caption",
			msg:  Message{Kind: MessageKindVideo, Text: "[VIDEO] Mira esto mañana"},
			want: "Mira esto mañana",
		},
		{
			name: "document caption without filename",
			msg: Message{
				Kind:     MessageKindDocument,
				FileName: "planos.pdf",
				Text:     "[DOCUMENT] planos.pdf Aquí están los planos",
			},
			want: "Aquí están los planos",
		},
		{
			name: "captionless document",
			msg: Message{
				Kind:     MessageKindDocument,
				FileName: "planos.pdf",
				Text:     "[DOCUMENT] planos.pdf",
			},
			want: "",
		},
		{
			name: "audio placeholder",
			msg:  Message{Kind: MessageKindAudio, Text: "[AUDIO 0:12]"},
			want: "",
		},
		{
			name: "audio transcript supplied by caller",
			msg:  Message{Kind: MessageKindAudio, Text: "Nos vemos mañana"},
			want: "Nos vemos mañana",
		},
		{
			name: "already normalized image caption",
			msg:  Message{Kind: MessageKindImage, Text: "Ese grifo ya está instalado"},
			want: "Ese grifo ya está instalado",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := translatableMessageText(tt.msg); got != tt.want {
				t.Fatalf("translatableMessageText() = %q, want %q", got, tt.want)
			}
		})
	}
}

// mkIncoming builds an incoming text message fixture for the
// decideAutoTranslateOutgoing tests. Only the fields the gate actually
// reads (FromMe, Text) need to be populated.
func mkIncoming(text string) Message { return Message{Text: text, FromMe: false} }

// mkOutgoing builds an outgoing text message fixture. The gate ignores
// outgoing messages entirely - this exists so the fixtures look like
// realistic interleaved threads instead of unrealistic incoming-only
// streams.
func mkOutgoing(text string) Message { return Message{Text: text, FromMe: true} }

// Real-world regression: the "Allan Pool piscina Oretina" thread has
// only 3 incoming messages over 2 months - 2 Spanish reminders followed
// by 1 English message - and the user's English reply was incorrectly
// sent verbatim instead of translated. Pin the fix: a contact who is
// 2-of-3 (66%) Spanish historically gets the auto-translate even when
// their most recent message was English, because slow-burn threads
// don't have enough sample size for the latest-message heuristic to
// be trustworthy.
func TestDecideAutoTranslateOutgoing_AllanThread_Translates(t *testing.T) {
	thread := []Message{
		mkIncoming("Hola Antón, para recordarte el mantenimiento de la piscina gracias"),
		mkOutgoing("Muchas gracias"),
		mkIncoming("Hola Anton, y disculpas por la respuesta tardía. Parece que los días tres meses pasamos. ¿Cuál tener algo?"),
		mkIncoming("Hi Jefes, just a reminder about the pool experience. Best regards"),
	}
	if !decideAutoTranslateOutgoing(thread) {
		t.Errorf("Allan thread (2 Spanish + 1 English from a Spanish-default contact) should auto-translate; got false")
	}
}

// Real-world regression: the "Padres de Lydia y Claire" thread is
// English with a single mostly-English message that opened with "Hola
// hola,". Auto-translating an English send into this thread would be
// the user's reported bug - confirm we don't.
func TestDecideAutoTranslateOutgoing_PadresThread_DoesNotTranslate(t *testing.T) {
	thread := []Message{
		mkIncoming("Hi! We will be by Casa Vic in a few minutes"),
		mkIncoming("Happy Monday! In preparation for a pick up time, would it be okay if Lydia come to us?"),
		mkIncoming("Hahaha ! I love that 😂 yess it's ok for us"),
		mkIncoming("I love are proactive you are 👌"),
		mkIncoming("I've to admit that the stress level of the pick up time can rise quickly when two or three kids are shouting at the same time when we are trying to spot other parents to get their approval 😅"),
		mkIncoming("I'm happy to alíviate your stress level today"),
		mkIncoming("I got Lydia, all good. I think I passed you without acknowledging because I was late …"),
		mkIncoming("You where pretty focus indeed 😂"),
		mkIncoming("Hola hola, Is 7h30 good for you or you would prefer now?"),
		mkIncoming("Yep"),
		mkIncoming("Good morning! Girls are asking if they can come to you today after school?"),
		mkIncoming("Yeah for sure we will take her home after school 😜"),
		mkIncoming("Thank you!"),
	}
	if decideAutoTranslateOutgoing(thread) {
		t.Errorf("English thread with one Spanish-greeting message must NOT auto-translate; got true")
	}
}

// A genuinely mixed-language contact (some English, some Spanish, both
// substantial) where the *most recent* incoming message was English:
// we're in the middle of an English exchange, defer to that and don't
// auto-translate the user's English reply into Spanish. This is the
// case the latest-message tiebreaker was designed for.
//
// "Mixed" here means below the 60% all-time threshold but above the
// 40% confident-thread bar - i.e. exactly the regime where we should
// take the latest-message hint.
func TestDecideAutoTranslateOutgoing_MixedContact_LatestEnglish_DoesNotTranslate(t *testing.T) {
	thread := []Message{
		mkIncoming("Hola, ¿cómo estás?"),
		mkIncoming("Mañana voy al supermercado por la tarde"),
		mkIncoming("Necesito comprar pan, leche y huevos"),
		mkIncoming("¿Vamos a la reunión a las tres?"),
		mkIncoming("hi how are you doing today"),
		mkIncoming("are you free this weekend for a coffee"),
		mkIncoming("I think we should meet up sometime soon"),
		mkIncoming("let me know what works best for your schedule"),
		mkIncoming("ok sounds good talk to you later"),
	}
	if decideAutoTranslateOutgoing(thread) {
		t.Errorf("mixed contact whose latest message was English must NOT auto-translate; got true")
	}
}

// Same mixed-language contact, but the most recent message was Spanish
// - flips the latest-message tiebreaker the other way.
func TestDecideAutoTranslateOutgoing_MixedContact_LatestSpanish_Translates(t *testing.T) {
	thread := []Message{
		mkIncoming("hi how are you doing today"),
		mkIncoming("are you free this weekend for a coffee"),
		mkIncoming("I think we should meet up sometime soon"),
		mkIncoming("let me know what works best for your schedule"),
		mkIncoming("ok sounds good talk to you later"),
		mkIncoming("Hola, ¿cómo estás?"),
		mkIncoming("Mañana voy al supermercado por la tarde"),
		mkIncoming("Necesito comprar pan, leche y huevos"),
		mkIncoming("¿Vamos a la reunión a las tres?"),
	}
	if !decideAutoTranslateOutgoing(thread) {
		t.Errorf("mixed contact whose latest message was Spanish should auto-translate; got false")
	}
}

// All-English thread - obviously must not auto-translate.
func TestDecideAutoTranslateOutgoing_AllEnglish_DoesNotTranslate(t *testing.T) {
	thread := []Message{
		mkIncoming("hey what's up"),
		mkIncoming("how was your weekend"),
		mkIncoming("we should grab dinner soon"),
		mkIncoming("let me know when you're free"),
		mkIncoming("looking forward to catching up"),
	}
	if decideAutoTranslateOutgoing(thread) {
		t.Errorf("all-English thread must NOT auto-translate; got true")
	}
}

// Empty / brand-new chat: no signal, never translate.
func TestDecideAutoTranslateOutgoing_EmptyThread_DoesNotTranslate(t *testing.T) {
	if decideAutoTranslateOutgoing(nil) {
		t.Errorf("empty thread must NOT auto-translate; got true")
	}
	if decideAutoTranslateOutgoing([]Message{}) {
		t.Errorf("empty-slice thread must NOT auto-translate; got true")
	}
}

// Outgoing-only thread (user sent a few messages, contact never
// replied): no signal from the contact, must not auto-translate.
func TestDecideAutoTranslateOutgoing_OutgoingOnly_DoesNotTranslate(t *testing.T) {
	thread := []Message{
		mkOutgoing("Hola, ¿estás disponible?"),
		mkOutgoing("Gracias!"),
		mkOutgoing("Mañana voy a pasar por la oficina"),
	}
	if decideAutoTranslateOutgoing(thread) {
		t.Errorf("thread with no incoming messages must NOT auto-translate; got true")
	}
}

const testVCard = "BEGIN:VCARD\r\nVERSION:3.0\r\nN:Doe;Jane;;;\r\nFN:Jane Doe\r\nTEL;type=CELL;waid=16505550100:+1 650-555-0100\r\nEND:VCARD"

func TestContactMessageIsStoredWithVCard(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	raw := &waProto.Message{ContactMessage: &waProto.ContactMessage{
		DisplayName: proto.String("Jane Doe (plumber)"),
		Vcard:       proto.String(testVCard),
		ContextInfo: &waProto.ContextInfo{IsForwarded: proto.Bool(true)},
	}}
	msg, ok := eh.messageFromInfo(types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat:    types.NewJID("120363203127855640", types.GroupServer),
			Sender:  types.NewJID("15551234567", types.DefaultUserServer),
			IsGroup: true,
		},
		ID: "contact-id",
	}, raw)
	if !ok {
		t.Fatal("contact card must not be dropped")
	}
	if msg.Kind != MessageKindContact || msg.Text != "[CONTACT] Jane Doe (plumber)" || !msg.Forwarded {
		t.Fatalf("unexpected contact normalization: kind=%q text=%q forwarded=%t", msg.Kind, msg.Text, msg.Forwarded)
	}
	if msg.RawMessage.GetContactMessage().GetVcard() != testVCard {
		t.Fatal("the full vCard must stay in RawMessage so it reaches the cache")
	}
	if translatableMessageText(msg) != "" {
		t.Fatal("a contact card label is not language and must not be translated")
	}
}

func TestContactsArrayMessageJoinsNamesAndFallsBackToVCard(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	msg, ok := eh.messageFromInfo(types.MessageInfo{
		MessageSource: types.MessageSource{Chat: types.NewJID("15551234567", types.DefaultUserServer)},
		ID:            "contacts-array-id",
	}, &waProto.Message{ContactsArrayMessage: &waProto.ContactsArrayMessage{
		DisplayName: proto.String("2 contacts"),
		Contacts: []*waProto.ContactMessage{
			{DisplayName: proto.String("Bob Builder")},
			{Vcard: proto.String(testVCard)}, // no display name: use FN
		},
		ContextInfo: &waProto.ContextInfo{IsForwarded: proto.Bool(true)},
	}})
	if !ok || msg.Kind != MessageKindContact {
		t.Fatalf("contacts array was not normalized: %#v", msg)
	}
	if msg.Text != "[CONTACT] Bob Builder, Jane Doe" || !msg.Forwarded {
		t.Fatalf("unexpected contacts array text=%q forwarded=%t", msg.Text, msg.Forwarded)
	}

	msg, ok = eh.messageFromInfo(types.MessageInfo{
		MessageSource: types.MessageSource{Chat: types.NewJID("15551234567", types.DefaultUserServer)},
		ID:            "contacts-array-unnamed",
	}, &waProto.Message{ContactsArrayMessage: &waProto.ContactsArrayMessage{
		DisplayName: proto.String("2 contacts"),
		Contacts:    []*waProto.ContactMessage{{}, {}},
	}})
	if !ok || msg.Text != "[CONTACT] 2 contacts" || msg.Forwarded {
		t.Fatalf("unnamed contacts array should use the array label, got text=%q forwarded=%t", msg.Text, msg.Forwarded)
	}
}

func TestVCardFullNameHandlesParameters(t *testing.T) {
	if got := vcardFullName("BEGIN:VCARD\nfn;CHARSET=UTF-8:José Pérez\nEND:VCARD"); got != "José Pérez" {
		t.Fatalf("expected FN with parameters to parse, got %q", got)
	}
	if got := vcardFullName("BEGIN:VCARD\nN:Doe;Jane\nEND:VCARD"); got != "" {
		t.Fatalf("vCard without FN should yield empty name, got %q", got)
	}
}

func TestContactCardSurvivesMessageCacheRoundTrip(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	db.AddMessage(Message{
		Id:        "contact-roundtrip",
		ChatId:    "120363203127855640@g.us",
		Timestamp: 1_767_300_000,
		Kind:      MessageKindContact,
		Text:      "[CONTACT] Jane Doe",
		Forwarded: true,
		RawMessage: &waProto.Message{ContactMessage: &waProto.ContactMessage{
			DisplayName: proto.String("Jane Doe"),
			Vcard:       proto.String(testVCard),
		}},
	}, false)
	db.SaveMessageCache() // TestMain points this at a temp dir

	loaded := &MessageDatabase{}
	loaded.Init()
	loaded.LoadMessageCache()
	msg, ok := loaded.GetMessage("contact-roundtrip")
	if !ok {
		t.Fatal("contact card missing after cache reload")
	}
	if msg.Kind != MessageKindContact || msg.Text != "[CONTACT] Jane Doe" || !msg.Forwarded {
		t.Fatalf("contact metadata lost in cache: %#v", msg)
	}
	if msg.RawMessage.GetContactMessage().GetVcard() != testVCard {
		t.Fatal("vCard lost in cache round trip")
	}
}

func TestContactForMessageIgnoresOwnPushNameInDirectChat(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}

	_, name, _ := eh.contactForMessage(types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat:     types.NewJID("50688717934", types.DefaultUserServer),
			IsFromMe: true,
		},
		PushName: "Anton",
	})

	if name == "Anton" {
		t.Fatal("our own push name must not label a 1:1 chat partner")
	}
}

func TestContactUpdateRenamesExistingChat(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	chatID := "50688717934@s.whatsapp.net"
	db.AddChat(Chat{Id: chatID, Name: "50688717934"})
	eh := &eventHandler{sm: &SessionManager{db: db}}

	eh.handleContactUpdate(&events.Contact{
		JID:    types.NewJID("50688717934", types.DefaultUserServer),
		Action: &waSyncAction.ContactAction{FullName: proto.String("Jose Andrey Topographer ESM")},
	})

	if got := db.GetIdName(chatID); got != "Jose Andrey Topographer ESM" {
		t.Fatalf("expected saved contact name, got %q", got)
	}
	if got := chatName(db, chatID); got != "Jose Andrey Topographer ESM" {
		t.Fatalf("chat title not updated, got %q", got)
	}
}

// Real-world regression: a contact who only ever sent voice messages, all in
// Spanish. Their stored Text is just the "[AUDIO …]" marker, so before the
// transcripts were consulted the chat looked language-less and the user's
// English reply went out untranslated.
func TestVoiceOnlySpanishThread_AutoTranslatesReplies(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	sm := &SessionManager{db: db}
	thread := []Message{
		{Id: "v1", Kind: MessageKindAudio, Text: "[AUDIO 0:04]"},
		{Id: "v2", Kind: MessageKindAudio, Text: "[AUDIO 0:12]"},
		{Id: "o1", Kind: MessageKindText, Text: "I don't think so; maybe you have the wrong number?", FromMe: true},
		{Id: "v3", Kind: MessageKindAudio, Text: "[AUDIO 0:09]"},
		{Id: "v4", Kind: MessageKindAudio, Text: "[AUDIO 0:03]"}, // not transcribed yet
	}
	db.StoreTranscription("v1", "Buenos días, es el terebro Antonieta.")
	db.StoreTranscription("v2", "Buenos días, le hablo a Aronio Maña. Usted está ahí para ver la madera, es que yo le dije para que iba a ir, pero bueno, yo no sé si usted está todavía no en ti.")
	db.StoreTranscription("v3", "No, creí que era el número de Antonieta Labrador, de una madera para ir a verla. Mayen, disculpe, gracias.")

	if decideAutoTranslateOutgoing(thread) {
		t.Fatal("precondition: the raw audio markers alone should not look Spanish")
	}
	samples := sm.incomingLanguageSamples(thread)
	if len(samples) != 3 {
		t.Fatalf("samples = %d, want the 3 transcribed voice messages", len(samples))
	}
	if !decideAutoTranslateOutgoing(samples) {
		t.Error("a voice-only Spanish chat should auto-translate replies")
	}
	if lang, _ := translate.DetectThreadLanguage(languageTexts(samples)); lang != "es" {
		t.Errorf("thread language = %q, want es", lang)
	}
}

type screenRecorder struct {
	noopUI
	screens [][]Message
}

func (r *screenRecorder) NewScreen(msgs []Message) { r.screens = append(r.screens, msgs) }

// Real-world regression: a chat opened while the message cache was still
// loading got only part of its history, and a reply sent minutes before the
// restart stayed missing until the chat was clicked again. Once the cache
// is loaded, the open chat must be re-sent in full.
func TestRestoreMessageCache_ResendsOpenChat(t *testing.T) {
	const chat = "50688199450@s.whatsapp.net"
	saved := &MessageDatabase{}
	saved.Init()
	saved.AddMessage(Message{Id: "in1", ChatId: chat, Timestamp: 100, Text: "Hola Anthon cómo estás?", Kind: MessageKindText}, false)
	saved.AddMessage(Message{Id: "out1", ChatId: chat, Timestamp: 130, FromMe: true, Text: "Sí, cualquier hora está bien.", Kind: MessageKindText}, false)
	saved.AddMessage(Message{Id: "in2", ChatId: chat, Timestamp: 400, Text: "Bueno eso no me afecta si fuera el caso", Kind: MessageKindText}, false)
	saved.SaveMessageCache()
	t.Cleanup(func() { os.Remove(config.GetMessageCacheFilePath()) })

	db := &MessageDatabase{}
	db.Init()
	ui := &screenRecorder{}
	sm := &SessionManager{db: db, uiHandler: ui, currentReceiver: chat}
	// The chat was opened before loading: the UI got only a live message.
	db.AddMessage(Message{Id: "in2", ChatId: chat, Timestamp: 400, Text: "Bueno eso no me afecta si fuera el caso", Kind: MessageKindText}, false)

	sm.restoreMessageCache()

	if len(ui.screens) != 1 {
		t.Fatalf("screens sent = %d, want 1 full re-send of the open chat", len(ui.screens))
	}
	var ids []string
	for _, m := range ui.screens[0] {
		ids = append(ids, m.Id)
	}
	if got, want := strings.Join(ids, ","), "in1,out1,in2"; got != want {
		t.Errorf("re-sent thread = %s, want %s", got, want)
	}
}

func TestRestoreMessageCache_NoOpenChat_SendsNothing(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	ui := &screenRecorder{}
	sm := &SessionManager{db: db, uiHandler: ui}
	sm.restoreMessageCache()
	if len(ui.screens) != 0 {
		t.Errorf("screens sent = %d, want 0 with no chat open", len(ui.screens))
	}
}

func TestGetAvatarDoesNotCacheTransientFailure(t *testing.T) {
	sm := &SessionManager{}
	sm.Init(noopUI{})
	if _, _, err := sm.GetAvatar("alice@s.whatsapp.net", true); !errors.Is(err, ErrAvatarUnavailable) {
		t.Fatalf("err = %v, want ErrAvatarUnavailable while disconnected", err)
	}
	sm.avatarMu.Lock()
	_, cached := sm.avatarCache["alice@s.whatsapp.net|preview"]
	sm.avatarMu.Unlock()
	if cached {
		t.Fatalf("a not-connected failure must not be cached; the photo would never load")
	}
}
