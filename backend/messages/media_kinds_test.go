package messages

import (
	"testing"

	waProto "go.mau.fi/whatsmeow/binary/proto"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func testGroupInfo(id string) types.MessageInfo {
	return types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat:    types.NewJID("120363203127855640", types.GroupServer),
			Sender:  types.NewJID("15551234567", types.DefaultUserServer),
			IsGroup: true,
		},
		ID: types.MessageID(id),
	}
}

func TestStickerMessageIsKeptAsDownloadableSticker(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	msg, ok := eh.messageFromInfo(testGroupInfo("sticker-id"), &waProto.Message{
		StickerMessage: &waProto.StickerMessage{Mimetype: proto.String("image/webp")},
	})
	if !ok {
		t.Fatal("stickers must not be dropped")
	}
	if msg.Kind != MessageKindSticker || msg.Text != "[STICKER]" || msg.MimeType != "image/webp" {
		t.Fatalf("unexpected sticker normalization: kind=%q text=%q mime=%q", msg.Kind, msg.Text, msg.MimeType)
	}
	if _, err := downloadableFromMessage(msg); err != nil {
		t.Fatalf("sticker must be downloadable: %v", err)
	}
	if translatableMessageText(msg) != "" {
		t.Fatal("a sticker has no text to translate")
	}
}

func TestAlbumChildImageIsUnwrapped(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	raw := &waProto.Message{
		AssociatedChildMessage: &waProto.FutureProofMessage{Message: &waProto.Message{
			ImageMessage: &waProto.ImageMessage{
				Mimetype: proto.String("image/jpeg"),
				Caption:  proto.String("view from the porch"),
			},
		}},
	}
	msg, ok := eh.messageFromInfo(testGroupInfo("album-child"), raw)
	if !ok {
		t.Fatal("album photos must not be dropped")
	}
	if msg.Kind != MessageKindImage || msg.Text != "[IMAGE] view from the porch" {
		t.Fatalf("unexpected album child: kind=%q text=%q", msg.Kind, msg.Text)
	}
	if _, err := downloadableFromMessage(msg); err != nil {
		t.Fatalf("album photo must be downloadable from its stored raw message: %v", err)
	}
}

func TestAlbumHeaderIsIgnoredQuietly(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	_, action, ok := eh.normalizeEventMessage(&events.Message{
		Info:    testGroupInfo("album-header"),
		Message: &waProto.Message{AlbumMessage: &waE2E.AlbumMessage{ExpectedImageCount: proto.Uint32(3)}},
	})
	if ok || action != "ignore" {
		t.Fatalf("album header should be ignored, got ok=%t action=%q", ok, action)
	}
}

func TestEditReplacesTextAndMarksEdited(t *testing.T) {
	db := &MessageDatabase{}
	db.Init()
	eh := &eventHandler{sm: &SessionManager{db: db}}
	original, ok := eh.messageFromInfo(testGroupInfo("orig"), &waProto.Message{Conversation: proto.String("So.")})
	if !ok {
		t.Fatal("original text should parse")
	}
	db.AddMessage(original, false)

	edit, action, ok := eh.normalizeEventMessage(&events.Message{
		Info: testGroupInfo("edit-envelope"),
		Message: &waProto.Message{ProtocolMessage: &waProto.ProtocolMessage{
			Type:          waProto.ProtocolMessage_MESSAGE_EDIT.Enum(),
			Key:           &waProto.MessageKey{ID: proto.String("orig")},
			EditedMessage: &waProto.Message{Conversation: proto.String("Si.")},
		}},
	})
	if !ok || action != "edit" || edit.Id != "orig" || edit.Text != "Si." {
		t.Fatalf("edit not normalized: ok=%t action=%q id=%q text=%q", ok, action, edit.Id, edit.Text)
	}

	updated, changed := db.ApplyMessageEdit(edit.Id, edit.Text)
	if !changed || updated.Text != "Si." || !updated.Edited {
		t.Fatalf("edit not applied: changed=%t %#v", changed, updated)
	}
	stored := db.GetMessages(original.ChatId)
	if len(stored) != 1 || stored[0].Text != "Si." || !stored[0].Edited {
		t.Fatalf("thread copy not updated: %#v", stored)
	}
	if _, changed := db.ApplyMessageEdit(edit.Id, edit.Text); changed {
		t.Fatal("re-applying the same edit must be a no-op")
	}
	if _, changed := db.ApplyMessageEdit("missing", "x"); changed {
		t.Fatal("an edit for an unknown message must not create one")
	}
}
