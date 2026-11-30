package whatsapp

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode/utf8"

	"watgbridge/database"
	"watgbridge/state"
	"watgbridge/utils"

	"github.com/PaulSonOfLars/gotgbot/v2"
	waTypes "go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"go.uber.org/zap"
)

const (
	tgMediaTypeText      = "text"
	tgMediaTypePhoto     = "photo"
	tgMediaTypeVideo     = "video"
	tgMediaTypeAnimation = "animation"
	tgMediaTypeDocument  = "document"
	tgMediaTypeAudio     = "audio"
	tgMediaTypeVoice     = "voice"
	tgMediaTypeOther     = "other"

	tgMaxTextRunes    = 4096
	tgMaxCaptionRunes = 1024

	revokedBadgeHTML       = "<i>🗑️ 已撤回</i>"
	revokedBadgeVisibleLen = 12
)

var htmlTagPattern = regexp.MustCompile(`<[^>]*>`)

// extractTelegramMediaMeta inspects the Telegram message returned by Bot API
// and classifies its media type plus reusable file_id (if applicable).
func extractTelegramMediaMeta(msg *gotgbot.Message) (string, string) {
	if msg == nil {
		return "", ""
	}
	if len(msg.Photo) > 0 {
		return tgMediaTypePhoto, msg.Photo[len(msg.Photo)-1].FileId
	}
	// Check Animation before Document because Telegram populates both fields for GIFs.
	if msg.Animation != nil {
		return tgMediaTypeAnimation, msg.Animation.FileId
	}
	if msg.Video != nil {
		return tgMediaTypeVideo, msg.Video.FileId
	}
	if msg.Document != nil {
		return tgMediaTypeDocument, msg.Document.FileId
	}
	if msg.Voice != nil {
		return tgMediaTypeVoice, msg.Voice.FileId
	}
	if msg.Audio != nil {
		return tgMediaTypeAudio, msg.Audio.FileId
	}
	if msg.Sticker != nil || msg.VideoNote != nil || msg.Contact != nil || msg.Location != nil {
		return tgMediaTypeOther, ""
	}
	if msg.Text != "" {
		return tgMediaTypeText, ""
	}
	return tgMediaTypeOther, ""
}

func stripHTMLToPlain(s string) string {
	return html.UnescapeString(htmlTagPattern.ReplaceAllString(s, ""))
}

func visibleRuneCount(s string) int {
	return utf8.RuneCountInString(stripHTMLToPlain(s))
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}

// formatRevokedHTML keeps the sender header un-struck, wraps the original body/caption
// in <s>...</s> strikethrough, and appends a concise revoked tag within Telegram's limit.
func formatRevokedHTML(headerHTML, bodyHTML string, maxVisibleRunes int) string {
	header := strings.TrimSpace(headerHTML)
	body := strings.TrimSpace(bodyHTML)

	if body == "" {
		if header == "" {
			return revokedBadgeHTML
		}
		return header + "\n\n" + revokedBadgeHTML
	}

	headerVisible := visibleRuneCount(header)
	sepVisible := 0
	if header != "" {
		sepVisible = 2
	}
	bodyBudget := maxVisibleRunes - headerVisible - sepVisible - revokedBadgeVisibleLen
	if bodyBudget < 20 {
		bodyBudget = 20
	}

	if visibleRuneCount(body) > bodyBudget {
		plain := stripHTMLToPlain(body)
		body = html.EscapeString(truncateRunes(plain, bodyBudget))
	}

	var struck string
	if strings.Contains(body, "\n") {
		struck = "<s>" + body + "</s>\n" + revokedBadgeHTML
	} else {
		struck = "<s>" + body + "</s>  " + revokedBadgeHTML
	}

	if header == "" {
		return struck
	}
	return header + "\n\n" + struck
}

func isMessageNotModifiedError(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "message is not modified")
}

func buildSpoilerInputMedia(mediaType, fileId, caption string) (gotgbot.InputMedia, bool) {
	if fileId == "" {
		return nil, false
	}
	switch mediaType {
	case tgMediaTypePhoto:
		return &gotgbot.InputMediaPhoto{
			Media:      gotgbot.InputFileByID(fileId),
			Caption:    caption,
			ParseMode:  gotgbot.ParseModeHTML,
			HasSpoiler: true,
		}, true
	case tgMediaTypeVideo:
		return &gotgbot.InputMediaVideo{
			Media:      gotgbot.InputFileByID(fileId),
			Caption:    caption,
			ParseMode:  gotgbot.ParseModeHTML,
			HasSpoiler: true,
		}, true
	case tgMediaTypeAnimation:
		return &gotgbot.InputMediaAnimation{
			Media:      gotgbot.InputFileByID(fileId),
			Caption:    caption,
			ParseMode:  gotgbot.ParseModeHTML,
			HasSpoiler: true,
		}, true
	default:
		return nil, false
	}
}

func sendRevokedReplyFallback(tgBot *gotgbot.Bot, pair database.MsgIdPair, deleterName string) {
	if pair.TgThreadId == 0 {
		return
	}
	_, _ = tgBot.SendMessage(pair.TgChatId,
		fmt.Sprintf("<i>🗑️ 已撤回（%s）</i>", html.EscapeString(deleterName)),
		&gotgbot.SendMessageOpts{
			MessageThreadId: pair.TgThreadId,
			ReplyParameters: &gotgbot.ReplyParameters{MessageId: pair.TgMsgId},
		})
}

func handleRevokedMessageInPlace(v *events.Message) {
	var (
		cfg         = state.State.Config
		logger      = state.State.Logger
		tgBot       = state.State.TelegramBot
		waClient    = state.State.WhatsAppClient
		protocolMsg = v.Message.GetProtocolMessage()
		waMsgId     = protocolMsg.GetKey().GetID()
		rawChatId   = v.Info.Chat.String()
		waChatId    = rawChatId
	)

	if !cfg.WhatsApp.SendRevokedMessageUpdates || waMsgId == "" {
		return
	}

	if v.Info.Chat.Server == waTypes.HiddenUserServer && waClient != nil && waClient.Store != nil {
		if pn, err := waClient.Store.LIDs.GetPNForLID(context.Background(), v.Info.Chat.ToNonAD()); err == nil && pn.User != "" {
			waChatId = pn.String()
		}
	}

	pair, err := database.MsgIdGetPairFromWa(waMsgId, waChatId)
	if (err != nil || pair.TgMsgId == 0) && waChatId != rawChatId {
		pair, err = database.MsgIdGetPairFromWa(waMsgId, rawChatId)
	}
	if err != nil || pair.TgChatId == 0 || pair.TgMsgId == 0 {
		return
	}

	deleter := v.Info.MessageSource.Sender
	var deleterName string
	if v.Info.IsFromMe {
		deleterName = "you"
	} else {
		deleterName = utils.WaGetContactName(deleter)
	}

	switch pair.TgMediaType {
	case tgMediaTypeText:
		revokedText := formatRevokedHTML(pair.TgHeader, pair.TgBody, tgMaxTextRunes)
		_, _, editErr := tgBot.EditMessageText(&gotgbot.EditMessageTextOpts{
			ChatId:             pair.TgChatId,
			MessageId:          pair.TgMsgId,
			Text:               revokedText,
			ParseMode:          gotgbot.ParseModeHTML,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
		if editErr == nil || isMessageNotModifiedError(editErr) {
			return
		}
		if logger != nil {
			logger.Warn("failed to edit revoked text message, falling back to reply",
				zap.String("wa_msg_id", waMsgId),
				zap.Int64("tg_msg_id", pair.TgMsgId),
				zap.Error(editErr),
			)
		}
		sendRevokedReplyFallback(tgBot, pair, deleterName)

	case tgMediaTypePhoto, tgMediaTypeVideo, tgMediaTypeAnimation:
		revokedCaption := formatRevokedHTML(pair.TgHeader, pair.TgBody, tgMaxCaptionRunes)
		if media, ok := buildSpoilerInputMedia(pair.TgMediaType, pair.TgFileId, revokedCaption); ok {
			_, _, editErr := tgBot.EditMessageMedia(media, &gotgbot.EditMessageMediaOpts{
				ChatId:    pair.TgChatId,
				MessageId: pair.TgMsgId,
			})
			if editErr == nil || isMessageNotModifiedError(editErr) {
				return
			}
			if logger != nil {
				logger.Warn("failed to edit revoked media with spoiler, falling back to caption edit",
					zap.String("wa_msg_id", waMsgId),
					zap.Int64("tg_msg_id", pair.TgMsgId),
					zap.Error(editErr),
				)
			}
		}

		_, _, capErr := tgBot.EditMessageCaption(&gotgbot.EditMessageCaptionOpts{
			ChatId:    pair.TgChatId,
			MessageId: pair.TgMsgId,
			Caption:   revokedCaption,
			ParseMode: gotgbot.ParseModeHTML,
		})
		if capErr == nil || isMessageNotModifiedError(capErr) {
			return
		}
		if logger != nil {
			logger.Warn("failed to edit revoked media caption, falling back to reply",
				zap.String("wa_msg_id", waMsgId),
				zap.Int64("tg_msg_id", pair.TgMsgId),
				zap.Error(capErr),
			)
		}
		sendRevokedReplyFallback(tgBot, pair, deleterName)

	case tgMediaTypeDocument, tgMediaTypeAudio, tgMediaTypeVoice:
		revokedCaption := formatRevokedHTML(pair.TgHeader, pair.TgBody, tgMaxCaptionRunes)
		_, _, capErr := tgBot.EditMessageCaption(&gotgbot.EditMessageCaptionOpts{
			ChatId:    pair.TgChatId,
			MessageId: pair.TgMsgId,
			Caption:   revokedCaption,
			ParseMode: gotgbot.ParseModeHTML,
		})
		if capErr == nil || isMessageNotModifiedError(capErr) {
			return
		}
		if logger != nil {
			logger.Warn("failed to edit revoked document/audio caption, falling back to reply",
				zap.String("wa_msg_id", waMsgId),
				zap.Int64("tg_msg_id", pair.TgMsgId),
				zap.Error(capErr),
			)
		}
		sendRevokedReplyFallback(tgBot, pair, deleterName)

	default:
		sendRevokedReplyFallback(tgBot, pair, deleterName)
	}
}
