package messages

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Chat-list context-menu actions. Each one acts on the chat it names, not on
// the open chat, and updates local state right away rather than waiting for
// WhatsApp's app-state echo (which arrives later as the matching event).
const (
	ChatActionArchive    = "archive"
	ChatActionUnarchive  = "unarchive"
	ChatActionPin        = "pin"
	ChatActionUnpin      = "unpin"
	ChatActionMute       = "mute"
	ChatActionUnmute     = "unmute"
	ChatActionBlock      = "block"
	ChatActionUnblock    = "unblock"
	ChatActionClear      = "clear"
	ChatActionDelete     = "delete"
	ChatActionExport     = "export"
	ChatActionLeaveGroup = "leave"
)

// blocklist caches the account's blocked contacts, keyed by chat ID (phone
// JIDs, with LIDs resolved).
type blocklist struct {
	mu      sync.RWMutex
	blocked map[string]bool
}

func (b *blocklist) contains(chatID string) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.blocked[chatID]
}

func (b *blocklist) set(chatID string, blocked bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.blocked == nil {
		b.blocked = make(map[string]bool)
	}
	if blocked {
		b.blocked[chatID] = true
	} else {
		delete(b.blocked, chatID)
	}
}

func (b *blocklist) replace(ids []string) {
	next := make(map[string]bool, len(ids))
	for _, id := range ids {
		next[id] = true
	}
	b.mu.Lock()
	b.blocked = next
	b.mu.Unlock()
}

// runChatAction handles the "chataction" command:
// Params = [action, chatID, muteSeconds, path].
func (sm *SessionManager) runChatAction(params []string) {
	if len(params) < 2 || params[1] == "" {
		sm.printCommandUsage("chataction", "[action[] [chat-id[]")
		return
	}
	action, chatID := params[0], params[1]
	param := func(i int) string {
		if len(params) > i {
			return params[i]
		}
		return ""
	}
	if action == ChatActionExport {
		sm.exportChat(chatID, param(3))
		return
	}
	if sm.client == nil || !sm.client.IsConnected() {
		sm.uiHandler.PrintError(errors.New("not connected to WhatsApp"))
		return
	}
	jid, err := types.ParseJID(chatID)
	if err != nil {
		sm.uiHandler.PrintError(fmt.Errorf("invalid chat id %q: %v", chatID, err))
		return
	}
	ctx := context.Background()

	switch action {
	case ChatActionArchive, ChatActionUnarchive:
		archive := action == ChatActionArchive
		ts, key := sm.lastMessageRange(chatID)
		if err := sm.client.SendAppState(ctx, appstate.BuildArchive(jid, archive, ts, key)); err != nil {
			sm.uiHandler.PrintError(fmt.Errorf("failed to %s chat: %v", action, err))
			return
		}
		sm.db.SetChatArchived(chatID, archive)
		if archive {
			// WhatsApp unpins a chat when it is archived.
			sm.db.SetChatPinned(chatID, false)
		}
	case ChatActionPin, ChatActionUnpin:
		pin := action == ChatActionPin
		if err := sm.client.SendAppState(ctx, appstate.BuildPin(jid, pin)); err != nil {
			sm.uiHandler.PrintError(fmt.Errorf("failed to %s chat: %v", action, err))
			return
		}
		sm.db.SetChatPinned(chatID, pin)
	case ChatActionMute:
		seconds, _ := strconv.ParseInt(param(2), 10, 64)
		duration := time.Duration(seconds) * time.Second
		patch := appstate.BuildMute(jid, true, duration)
		if err := sm.client.SendAppState(ctx, patch); err != nil {
			sm.uiHandler.PrintError(fmt.Errorf("failed to mute chat: %v", err))
			return
		}
		sm.setChatMutedUntil(chatID, muteEnd(patch.Mutations[0].Value.GetMuteAction()))
	case ChatActionUnmute:
		if err := sm.client.SendAppState(ctx, appstate.BuildMute(jid, false, 0)); err != nil {
			sm.uiHandler.PrintError(fmt.Errorf("failed to unmute chat: %v", err))
			return
		}
		sm.setChatMutedUntil(chatID, time.Time{})
	case ChatActionBlock, ChatActionUnblock:
		if jid.Server == types.GroupServer {
			sm.uiHandler.PrintError(errors.New("groups can't be blocked"))
			return
		}
		change := events.BlocklistChangeActionBlock
		if action == ChatActionUnblock {
			change = events.BlocklistChangeActionUnblock
		}
		list, err := sm.client.UpdateBlocklist(ctx, jid, change, "")
		if err != nil {
			sm.uiHandler.PrintError(fmt.Errorf("failed to %s contact: %v", action, err))
			return
		}
		if list != nil {
			sm.blocked.replace(sm.blocklistIDs(list.Items))
		} else {
			sm.blocked.set(chatID, action == ChatActionBlock)
		}
	case ChatActionClear:
		ts, key := sm.lastMessageRange(chatID)
		if err := sm.client.SendAppState(ctx, buildClearChat(jid, ts, key)); err != nil {
			sm.uiHandler.PrintError(fmt.Errorf("failed to clear chat: %v", err))
			return
		}
		sm.applyClearChat(chatID, ts)
	case ChatActionDelete:
		ts, key := sm.lastMessageRange(chatID)
		if err := sm.client.SendAppState(ctx, appstate.BuildDeleteChat(jid, ts, key, false)); err != nil {
			sm.uiHandler.PrintError(fmt.Errorf("failed to delete chat: %v", err))
			return
		}
		sm.applyDeleteChat(chatID, ts)
	case ChatActionLeaveGroup:
		if jid.Server != types.GroupServer {
			sm.uiHandler.PrintError(errors.New("not a group"))
			return
		}
		if err := sm.client.LeaveGroup(ctx, jid); err != nil {
			sm.uiHandler.PrintError(err)
			return
		}
		sm.uiHandler.PrintText("Left " + sm.chatDisplayName(chatID))
	default:
		sm.uiHandler.PrintError(fmt.Errorf("unknown chat action %q", action))
		return
	}
	sm.uiHandler.SetChats(sm.db.GetChatIds())
	sm.db.SaveChatCache()
}

// buildClearChat mirrors appstate.BuildDeleteChat for WhatsApp's "Clear
// chat" (index: clearChat, chat, keep starred, delete media).
func buildClearChat(target types.JID, lastMessageTimestamp time.Time, lastMessageKey *waCommon.MessageKey) appstate.PatchInfo {
	patch := appstate.BuildDeleteChat(target, lastMessageTimestamp, lastMessageKey, false)
	mutation := &patch.Mutations[0]
	mutation.Index = []string{appstate.IndexClearChat, target.String(), "1", "0"}
	mutation.Value.ClearChatAction = &waSyncAction.ClearChatAction{MessageRange: mutation.Value.GetDeleteChatAction().GetMessageRange()}
	mutation.Value.DeleteChatAction = nil
	return patch
}

// lastMessageRange identifies the newest message WhatsApp's archive, clear
// and delete actions apply up to.
func (sm *SessionManager) lastMessageRange(chatID string) (time.Time, *waCommon.MessageKey) {
	msg, ok := sm.db.GetLatestMessage(chatID)
	if !ok {
		return time.Time{}, nil
	}
	key := &waCommon.MessageKey{
		RemoteJID: &chatID,
		FromMe:    &msg.FromMe,
		ID:        &msg.Id,
	}
	if strings.HasSuffix(chatID, GROUPSUFFIX) && !msg.FromMe && msg.SenderId != "" {
		key.Participant = &msg.SenderId
	}
	return time.Unix(int64(msg.Timestamp), 0), key
}

// applyClearChat removes the chat's messages up to upTo (zero: all of them).
// A clear replayed from an old app-state sync must not take newer messages.
func (sm *SessionManager) applyClearChat(chatID string, upTo time.Time) {
	if sm.db.ClearChatMessages(chatID, unixOrZero(upTo)) == 0 {
		return
	}
	if sm.currentReceiver == chatID {
		sm.uiHandler.NewScreen(sm.getMessages(chatID))
	}
	sm.db.SaveMessageCache()
}

// applyDeleteChat removes the chat, unless messages newer than the delete
// arrived since (then only the older ones go, as in WhatsApp).
func (sm *SessionManager) applyDeleteChat(chatID string, upTo time.Time) {
	if _, ok := sm.db.GetChat(chatID); !ok {
		return
	}
	if !sm.db.DeleteChat(chatID, unixOrZero(upTo)) {
		if sm.currentReceiver == chatID {
			sm.uiHandler.NewScreen(sm.getMessages(chatID))
		}
	} else if sm.currentReceiver == chatID {
		sm.currentReceiver = ""
	}
	sm.db.SaveMessageCache()
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func (eh *eventHandler) handleClearChat(v *events.ClearChat) {
	chatID := eh.resolveLID(v.JID).String()
	eh.sm.applyClearChat(chatID, rangeEnd(v.Action.GetMessageRange()))
	eh.sm.scheduleChatRefresh()
}

func (eh *eventHandler) handleDeleteChat(v *events.DeleteChat) {
	chatID := eh.resolveLID(v.JID).String()
	eh.sm.applyDeleteChat(chatID, rangeEnd(v.Action.GetMessageRange()))
	eh.sm.scheduleChatRefresh()
}

// rangeEnd is the newest message time an app-state action covers; actions
// without a range fall back to their own timestamp handling by the caller.
func rangeEnd(r *waSyncAction.SyncActionMessageRange) time.Time {
	if r == nil || r.GetLastMessageTimestamp() == 0 {
		return time.Time{}
	}
	return time.Unix(r.GetLastMessageTimestamp(), 0)
}

func (sm *SessionManager) chatDisplayName(chatID string) string {
	if chat, ok := sm.db.GetChat(chatID); ok && chat.Name != "" {
		return chat.Name
	}
	return sm.db.GetIdName(chatID)
}

// blocklistIDs maps blocklist entries to chat IDs, resolving LIDs to the
// phone-number JIDs chats are keyed by.
func (sm *SessionManager) blocklistIDs(items []types.BlocklistItem) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		jid := item.PN
		if jid.IsEmpty() {
			jid = item.LID
		}
		if jid.IsEmpty() {
			continue
		}
		ids = append(ids, sm.eventHandler.resolveLID(jid).String())
	}
	return ids
}

// refreshBlocklist loads the account's blocklist; called on connect and when
// WhatsApp says the list changed wholesale.
func (sm *SessionManager) refreshBlocklist() {
	if sm.client == nil {
		return
	}
	list, err := sm.client.GetBlocklist(context.Background(), "")
	if err != nil || list == nil {
		if err != nil {
			fmt.Fprintf(os.Stdout, "[blocklist] fetch failed error=%q\n", err)
		}
		return
	}
	sm.blocked.replace(sm.blocklistIDs(list.Items))
	sm.scheduleChatRefresh()
}

func (eh *eventHandler) handleBlocklist(v *events.Blocklist) {
	if v.Action == events.BlocklistActionModify || len(v.Changes) == 0 {
		go eh.sm.refreshBlocklist()
		return
	}
	for _, change := range v.Changes {
		chatID := eh.resolveLID(change.JID).String()
		eh.sm.blocked.set(chatID, change.Action == events.BlocklistChangeActionBlock)
	}
	eh.sm.scheduleChatRefresh()
}

// exportChat writes the chat as plain text in WhatsApp's export format:
// "[12/9/26, 7:48:20 AM] Name: text", one message per line.
func (sm *SessionManager) exportChat(chatID, path string) {
	if path == "" {
		sm.uiHandler.PrintError(errors.New("export: no destination file"))
		return
	}
	msgs := sm.db.GetMessages(chatID)
	selfName := "You"
	if sm.client != nil && sm.client.Store != nil && sm.client.Store.PushName != "" {
		selfName = sm.client.Store.PushName
	}
	var b strings.Builder
	for _, msg := range msgs {
		b.WriteString(exportLine(msg, selfName))
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		sm.uiHandler.PrintError(fmt.Errorf("export failed: %v", err))
		return
	}
	sm.uiHandler.PrintText(fmt.Sprintf("Exported %d messages to %s", len(msgs), path))
}

func exportLine(msg Message, selfName string) string {
	ts := time.Unix(int64(msg.Timestamp), 0).Local().Format("1/2/06, 3:04:05 PM")
	sender := selfName
	if !msg.FromMe {
		sender = msg.ContactName
		if sender == "" {
			sender = msg.SenderId
		}
	}
	return fmt.Sprintf("[%s] %s: %s", ts, sender, exportText(msg))
}

// exportText replaces media placeholders the way WhatsApp's export does
// ("image omitted"), keeping any caption.
func exportText(msg Message) string {
	text := strings.TrimSpace(msg.Text)
	if strings.HasPrefix(text, "[message revoked]") {
		if msg.FromMe {
			return "You deleted this message."
		}
		return "This message was deleted."
	}
	omitted := map[MessageKind]string{
		MessageKindImage:    "image omitted",
		MessageKindVideo:    "video omitted",
		MessageKindAudio:    "audio omitted",
		MessageKindDocument: "document omitted",
		MessageKindSticker:  "sticker omitted",
	}[msg.Kind]
	if omitted == "" {
		return text
	}
	if msg.Kind == MessageKindDocument && msg.FileName != "" {
		omitted = msg.FileName + " document omitted"
	}
	if strings.HasPrefix(text, "[") {
		if end := strings.Index(text, "]"); end >= 0 {
			text = strings.TrimSpace(text[end+1:])
		}
	}
	if msg.Kind == MessageKindDocument && strings.HasPrefix(text, msg.FileName) {
		text = strings.TrimSpace(strings.TrimPrefix(text, msg.FileName))
	}
	if text == "" {
		return omitted
	}
	return omitted + "\n" + text
}
