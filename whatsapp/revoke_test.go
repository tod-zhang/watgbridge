package whatsapp

import (
	"errors"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
)

func TestExtractTelegramMediaMeta(t *testing.T) {
	tests := []struct {
		name     string
		msg      *gotgbot.Message
		wantType string
		wantFile string
	}{
		{
			name:     "nil message",
			msg:      nil,
			wantType: "",
			wantFile: "",
		},
		{
			name:     "text message",
			msg:      &gotgbot.Message{Text: "show"},
			wantType: tgMediaTypeText,
			wantFile: "",
		},
		{
			name: "photo chooses largest size",
			msg: &gotgbot.Message{
				Photo: []gotgbot.PhotoSize{
					{FileId: "small"},
					{FileId: "large"},
				},
			},
			wantType: tgMediaTypePhoto,
			wantFile: "large",
		},
		{
			name: "animation takes precedence over document",
			msg: &gotgbot.Message{
				Animation: &gotgbot.Animation{FileId: "anim-id"},
				Document:  &gotgbot.Document{FileId: "doc-id"},
			},
			wantType: tgMediaTypeAnimation,
			wantFile: "anim-id",
		},
		{
			name:     "video",
			msg:      &gotgbot.Message{Video: &gotgbot.Video{FileId: "vid-id"}},
			wantType: tgMediaTypeVideo,
			wantFile: "vid-id",
		},
		{
			name:     "document",
			msg:      &gotgbot.Message{Document: &gotgbot.Document{FileId: "doc-id"}},
			wantType: tgMediaTypeDocument,
			wantFile: "doc-id",
		},
		{
			name:     "audio",
			msg:      &gotgbot.Message{Audio: &gotgbot.Audio{FileId: "aud-id"}},
			wantType: tgMediaTypeAudio,
			wantFile: "aud-id",
		},
		{
			name:     "voice",
			msg:      &gotgbot.Message{Voice: &gotgbot.Voice{FileId: "voice-id"}},
			wantType: tgMediaTypeVoice,
			wantFile: "voice-id",
		},
		{
			name:     "sticker is other",
			msg:      &gotgbot.Message{Sticker: &gotgbot.Sticker{FileId: "stk-id"}},
			wantType: tgMediaTypeOther,
			wantFile: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotType, gotFile := extractTelegramMediaMeta(tc.msg)
			if gotType != tc.wantType || gotFile != tc.wantFile {
				t.Fatalf("extractTelegramMediaMeta() = (%q, %q), want (%q, %q)", gotType, gotFile, tc.wantType, tc.wantFile)
			}
		})
	}
}

func TestFormatRevokedHTML(t *testing.T) {
	t.Run("single line text with sender header", func(t *testing.T) {
		got := formatRevokedHTML("🧑: <b>Viterbo Ramos</b>\n\n", "show", tgMaxTextRunes)
		want := "🧑: <b>Viterbo Ramos</b>\n\n<s>show</s>  <i>🗑️ 已撤回</i>"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("single line text without header", func(t *testing.T) {
		got := formatRevokedHTML("\n", "show", tgMaxTextRunes)
		want := "<s>show</s>  <i>🗑️ 已撤回</i>"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("multiline text", func(t *testing.T) {
		got := formatRevokedHTML("🧑: <b>Alice</b>\n", "line 1\nline 2", tgMaxTextRunes)
		want := "🧑: <b>Alice</b>\n\n<s>line 1\nline 2</s>\n<i>🗑️ 已撤回</i>"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("media without caption and without header", func(t *testing.T) {
		got := formatRevokedHTML("\n", "", tgMaxCaptionRunes)
		want := "<i>🗑️ 已撤回</i>"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("media without caption with header", func(t *testing.T) {
		got := formatRevokedHTML("🧑: <b>Alice</b>\n\n", "", tgMaxCaptionRunes)
		want := "🧑: <b>Alice</b>\n\n<i>🗑️ 已撤回</i>"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("long caption truncates safely within Telegram limit", func(t *testing.T) {
		longBody := strings.Repeat("測試", 700)
		got := formatRevokedHTML("🧑: <b>Alice</b>\n\n", longBody, tgMaxCaptionRunes)
		if visibleRuneCount(got) > tgMaxCaptionRunes {
			t.Fatalf("visible length %d exceeds max %d", visibleRuneCount(got), tgMaxCaptionRunes)
		}
		if !strings.Contains(got, "<s>") || !strings.Contains(got, "</s>") || !strings.Contains(got, "🗑️ 已撤回") {
			t.Fatalf("missing expected formatting in %q", got)
		}
	})
}

func TestBuildSpoilerInputMedia(t *testing.T) {
	media, ok := buildSpoilerInputMedia(tgMediaTypePhoto, "photo-123", "<i>🗑️ 已撤回</i>")
	if !ok {
		t.Fatal("expected photo spoiler media")
	}
	photo, ok := media.(*gotgbot.InputMediaPhoto)
	if !ok || !photo.HasSpoiler || photo.ParseMode != gotgbot.ParseModeHTML {
		t.Fatalf("unexpected photo media: %#v", media)
	}

	if _, ok := buildSpoilerInputMedia(tgMediaTypeDocument, "doc-123", "cap"); ok {
		t.Fatal("document should not build spoiler input media")
	}
}

func TestIsMessageNotModifiedError(t *testing.T) {
	if !isMessageNotModifiedError(errors.New("unable to editMessageText: Bad Request: message is not modified")) {
		t.Fatal("expected message not modified error to match")
	}
	if isMessageNotModifiedError(errors.New("some other error")) {
		t.Fatal("unexpected match")
	}
}
