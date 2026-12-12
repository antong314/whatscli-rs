package server

import (
	"bytes"
	"strings"
	"testing"

	pb "github.com/antong314/whatscli-rs/backend/gen/pb"
	"github.com/antong314/whatscli-rs/backend/messages"
	waProto "go.mau.fi/whatsmeow/binary/proto"
)

func TestCommandNameForMediaKind(t *testing.T) {
	tests := []struct {
		kind pb.MessageKind
		want string
	}{
		{pb.MessageKind_IMAGE, "sendimage"},
		{pb.MessageKind_VIDEO, "sendvideo"},
		{pb.MessageKind_AUDIO, "sendaudio"},
		{pb.MessageKind_DOCUMENT, "upload"},
		{pb.MessageKind_UNKNOWN, "upload"},
	}
	for _, test := range tests {
		if got := commandNameForMediaKind(test.kind); got != test.want {
			t.Errorf("commandNameForMediaKind(%v) = %q, want %q", test.kind, got, test.want)
		}
	}
}

func TestHandleClientMessagePreservesImageKind(t *testing.T) {
	sm := &messages.SessionManager{CommandChannel: make(chan messages.Command, 1)}
	server := &WhatsCLIServer{sm: sm}
	server.handleClientMessage(&pb.ClientMessage{
		Msg: &pb.ClientMessage_SendMedia{SendMedia: &pb.SendMedia{
			ChatId:   "chat@s.whatsapp.net",
			FilePath: "/tmp/pasted.png",
			Kind:     pb.MessageKind_IMAGE,
		}},
	})

	command := <-sm.CommandChannel
	if command.Name != "sendimage" {
		t.Fatalf("pasted image became %q command, want sendimage", command.Name)
	}
	if len(command.Params) != 1 || command.Params[0] != "/tmp/pasted.png" {
		t.Fatalf("unexpected image parameters: %#v", command.Params)
	}
}

func TestEmbeddedMediaPreview(t *testing.T) {
	want := []byte("historical preview")
	tests := []struct {
		name string
		raw  *waProto.Message
	}{
		{
			name: "image",
			raw: &waProto.Message{ImageMessage: &waProto.ImageMessage{
				JPEGThumbnail: want,
			}},
		},
		{
			name: "video",
			raw: &waProto.Message{VideoMessage: &waProto.VideoMessage{
				JPEGThumbnail: want,
			}},
		},
		{
			name: "document",
			raw: &waProto.Message{DocumentMessage: &waProto.DocumentMessage{
				JPEGThumbnail: want,
			}},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := embeddedMediaPreview(messages.Message{RawMessage: test.raw})
			if !bytes.Equal(got, want) {
				t.Fatalf("embeddedMediaPreview() = %q, want %q", got, want)
			}
		})
	}
}

func TestEmbeddedMediaPreviewMissing(t *testing.T) {
	if got := embeddedMediaPreview(messages.Message{}); got != nil {
		t.Fatalf("embeddedMediaPreview() = %q, want nil", got)
	}
}

func TestMediaLogTokenMatchesClientDiagnostics(t *testing.T) {
	if got, want := mediaLogToken("3AA922849B81E451E12D"), "8bf7f295b4c99a98"; got != want {
		t.Fatalf("mediaLogToken() = %q, want %q", got, want)
	}
}

func TestMessageToProtoMapsContactCards(t *testing.T) {
	msg := messageToProto(messages.Message{
		Id:   "contact-id",
		Kind: messages.MessageKindContact,
		Text: "[CONTACT] Jane Doe",
	})
	if msg.Kind != pb.MessageKind_CONTACT || msg.Text != "[CONTACT] Jane Doe" {
		t.Fatalf("contact card mapped to kind=%v text=%q", msg.Kind, msg.Text)
	}
}

func TestChatToProtoPreviewIsCompact(t *testing.T) {
	long := strings.Repeat("é", chatPreviewMaxRunes+40)
	proto := chatToProto(messages.Chat{
		Id:    "alice@s.whatsapp.net",
		Muted: true,
		Preview: &messages.Message{
			Id:          "m1",
			Text:        long,
			Kind:        messages.MessageKindImage,
			FromMe:      true,
			Status:      messages.MessageStatusDelivered,
			Reactions:   []messages.MessageReaction{{SenderId: "bob", Emoji: "👍"}},
			PollOptions: []messages.PollOption{{Text: "x"}},
		},
	})
	if !proto.GetMuted() {
		t.Fatalf("muted not carried over")
	}
	p := proto.GetPreview()
	if p == nil || p.GetKind() != pb.MessageKind_IMAGE || p.GetStatus() != pb.MessageStatus_MESSAGE_STATUS_DELIVERED || !p.GetFromMe() {
		t.Fatalf("preview = %+v", p)
	}
	if got := len([]rune(p.GetText())); got != chatPreviewMaxRunes {
		t.Fatalf("preview text runes = %d, want %d", got, chatPreviewMaxRunes)
	}
	if len(p.GetReactions()) != 0 || len(p.GetPollOptions()) != 0 {
		t.Fatalf("preview should drop reactions and poll options")
	}
}

func TestEveryChatActionHasACommandName(t *testing.T) {
	for value, name := range pb.ChatAction_Action_name {
		action := pb.ChatAction_Action(value)
		if action == pb.ChatAction_ACTION_UNSPECIFIED {
			continue
		}
		if chatActionNames[action] == "" {
			t.Errorf("chat action %s has no backend command", name)
		}
	}
}

func TestMessageToProtoCarriesMediaDimensions(t *testing.T) {
	width, height := uint32(1200), uint32(1600)
	msg := messageToProto(messages.Message{
		Id:   "photo",
		Kind: messages.MessageKindImage,
		RawMessage: &waProto.Message{
			ImageMessage: &waProto.ImageMessage{Width: &width, Height: &height},
		},
	})
	if msg.GetWidth() != width || msg.GetHeight() != height {
		t.Fatalf("dimensions = %dx%d, want %dx%d", msg.GetWidth(), msg.GetHeight(), width, height)
	}
	if plain := messageToProto(messages.Message{Id: "text"}); plain.GetWidth() != 0 || plain.GetHeight() != 0 {
		t.Fatalf("text message got dimensions %dx%d", plain.GetWidth(), plain.GetHeight())
	}
}
