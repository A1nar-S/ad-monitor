// Package telegram delivers notifications to Telegram chats through the Bot
// API: a listing as a photo with a caption, or as text when it has none.
package telegram

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"unicode/utf16"

	"github.com/A1nar-S/advertisiment-monitoring/internal/events"
	"github.com/A1nar-S/advertisiment-monitoring/internal/notifications"
	"github.com/A1nar-S/advertisiment-monitoring/internal/platform/telegram"
)

// Kind is the channel kind Telegram chats have.
const Kind = "telegram"

// Telegram's limits on visible text, counted as it counts offsets, in UTF-16
// units: most emojis are two.
const (
	maxCaption = 1024
	maxText    = 4096
)

// Notifier posts to any chat the bot may write to; one bot serves every user.
type Notifier struct{ c *telegram.Client }

func New(c *telegram.Client) *Notifier { return &Notifier{c: c} }

func (n *Notifier) Kind() string { return Kind }

func (n *Notifier) NotifyText(ctx context.Context, chat, msg string) error {
	_, err := n.c.SendMessage(ctx, chat, telegram.HTML(msg), nil, false)
	return classify(err)
}

// NotifyListing sends the ad's photo with the facts as its caption. A photo
// Telegram can't fetch falls back to a text message.
func (n *Notifier) NotifyListing(ctx context.Context, chat string, l events.ListingDiscovered, lang string) error {
	if l.ImageURL != "" {
		err := n.c.SendPhoto(ctx, chat, l.ImageURL, listingHTML(l, lang, maxCaption))
		var te *telegram.Error
		if err == nil || !errors.As(err, &te) || te.Code != http.StatusBadRequest || telegram.Undeliverable(err) {
			return classify(err)
		}
	}
	_, err := n.c.SendMessage(ctx, chat, listingHTML(l, lang, maxText), nil, true)
	return classify(err)
}

func classify(err error) error {
	if telegram.Undeliverable(err) {
		return fmt.Errorf("%w: %w", notifications.ErrUndeliverable, err)
	}
	return err
}

// listingHTML renders a listing in lang in at most limit visible
// characters. Of a fact that doesn't fit, the last lines are left out; if
// its first doesn't fit either, all of it.
func listingHTML(l events.ListingDiscovered, lang string, limit int) string {
	w := notifications.WordsIn(lang)
	var c caption
	heading := w.NewListing
	if l.RepostOf != nil {
		heading = w.Reposted
	}
	c.line("<b>"+heading+"</b>", heading)
	if t := strings.TrimSpace(l.Title); t != "" {
		t = truncate(strings.Join(strings.Fields(t), " "), 300)
		c.line(html.EscapeString(t), t)
	}
	if l.Price != "" {
		c.line("💰 <b>"+html.EscapeString(l.Price)+"</b>", "💰 "+l.Price)
	}
	if l.RepostOf != nil {
		t := "♻️ " + notifications.RepostText(l, lang)
		c.line(html.EscapeString(t), t)
	}
	var tail caption
	if l.URL != "" {
		t := fmt.Sprintf(w.ViewOn, l.Source)
		tail.line(`<a href="`+html.EscapeString(l.URL)+`">`+html.EscapeString(t)+"</a>", t)
	}
	if l.ExternalID != "" {
		tail.line("ID: "+html.EscapeString(l.ExternalID), "ID: "+l.ExternalID)
	}
	for _, f := range l.Fields {
		name := f.NameIn(lang)
		for value, more := f.Value, true; more; value, more = cutLastLine(value) {
			t := name + ": " + value
			if c.n+1+length(t)+1+tail.n <= limit {
				c.line("<b>"+html.EscapeString(name)+"</b>: "+html.EscapeString(value), t)
				break
			}
		}
	}
	if c.n+1+tail.n > limit {
		return c.html.String()
	}
	return c.html.String() + "\n" + tail.html.String()
}

// caption builds HTML lines and counts their visible characters.
type caption struct {
	html strings.Builder
	n    int
}

func (c *caption) line(h, visible string) {
	if c.html.Len() > 0 {
		c.html.WriteString("\n")
		c.n++
	}
	c.html.WriteString(h)
	c.n += length(visible)
}

// length is how long Telegram finds s.
func length(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// cutLastLine is s without its last line; ok is false when it has only one.
func cutLastLine(s string) (rest string, ok bool) {
	i := strings.LastIndexByte(s, '\n')
	if i < 0 {
		return "", false
	}
	return s[:i], true
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
