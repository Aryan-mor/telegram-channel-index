package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Aryan-mor/telegram-channel-index/internal/store"
	"github.com/Aryan-mor/telegram-channel-index/internal/tags"
)

const (
	// notifyEvery is the pause between two rounds of notices. Channels that arrive within it
	// share one message.
	notifyEvery = 5 * time.Second
	// sendGap keeps notices under Telegram's limit of about 30 messages per second.
	sendGap = 50 * time.Millisecond
	// unsubPrefix marks the callback data of a button under a notice.
	unsubPrefix = "unsub:"
)

// Sender sends one notice and its buttons to a chat: a numeric id, or "@name" for a bot.
type Sender func(ctx context.Context, addr, text string, rows [][]Button) error

// ErrUnreachable is what a Sender returns for a chat that takes no message from the bot.
var ErrUnreachable = errors.New("subscriber unreachable")

// addr is where notices for a sender go. Telegram addresses a bot by its username.
func (f From) addr() string {
	if f.IsBot && f.Username != "" {
		return "@" + f.Username
	}
	return strconv.FormatInt(f.ID, 10)
}

// subscription handles /subscribe and /unsubscribe. /subscribe alone lists the sender's tags.
func (s *Service) subscription(ctx context.Context, in Incoming, name, args string) []Action {
	f := strings.Fields(args)
	list := len(f) == 0 && name == "/subscribe"
	if !list && len(f) != 1 {
		return nil
	}
	var tag string
	if !list {
		if tag = tags.Canon(f[0]); tag == "" {
			return s.say(in, "no")
		}
	}
	if !s.lim.allow(s.idKey("r:", in.From.ID), s.cfg.SearchesPerHour, time.Hour, s.cfg.Now()) {
		return s.say(in, "limited")
	}
	switch {
	case list:
		mine, err := s.st.Subscriptions(ctx, in.From.ID)
		if err != nil {
			return s.fail(in)
		}
		if len(mine) == 0 {
			return s.say(in, "none")
		}
		return s.say(in, strings.Join(mine, "\n"))
	case name == "/unsubscribe":
		ok, err := s.st.Unsubscribe(ctx, in.From.ID, tag)
		if err != nil {
			return s.fail(in)
		}
		if !ok {
			return s.say(in, "no")
		}
		return s.say(in, "ok")
	default:
		if err := s.st.Subscribe(ctx, in.From.ID, tag, in.From.addr()); err != nil {
			return s.fail(in)
		}
		return s.say(in, "ok "+tag)
	}
}

// pressUnsubscribe acts on a button under a notice. It answers like /unsubscribe.
func (s *Service) pressUnsubscribe(ctx context.Context, in Incoming, tag string) []Action {
	a := s.subscription(ctx, in, "/unsubscribe", tag)
	if len(a) == 0 {
		return s.answer(in, "no")
	}
	return s.answer(in, a[0].Text)
}

// unsubscribeButtons offers one button for each followed tag that a notice is about.
func unsubscribeButtons(notices []store.Notice) [][]Button {
	var followed []string
	for _, n := range notices {
		followed = append(followed, strings.Fields(n.Tags)...)
	}
	slices.Sort(followed)
	var rows [][]Button
	for _, t := range slices.Compact(followed) {
		rows = append(rows, []Button{{Text: "Unsubscribe " + t, Data: unsubPrefix + t}})
	}
	return rows
}

// RunNotifier announces new channels until ctx ends.
func (s *Service) RunNotifier(ctx context.Context, send Sender, log *slog.Logger) {
	for ctx.Err() == nil {
		if err := s.Notify(ctx, send); err != nil && ctx.Err() == nil {
			log.Warn("notify failed", "err", err)
		}
		sleep(ctx, notifyEvery)
	}
}

// Notify sends one message to every subscriber with new channels. A failure for one subscriber
// does not hold back the others.
func (s *Service) Notify(ctx context.Context, send Sender) error {
	subs, err := s.st.Waiting(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, sub := range subs {
		if err := s.notifyOne(ctx, sub, send); err != nil {
			errs = append(errs, fmt.Errorf("subscriber %d: %w", sub.User, err))
		}
		sleep(ctx, sendGap)
	}
	return errors.Join(errs...)
}

// notifyOne sends one subscriber's next batch. What fails for a passing reason stays queued.
// A batch nobody can receive is dropped, and the subscription stays.
func (s *Service) notifyOne(ctx context.Context, sub store.Subscriber, send Sender) error {
	role, err := s.role(ctx, sub.User)
	if err != nil {
		return err
	}
	notices, err := s.st.Unsent(ctx, sub.User, pageSize)
	if err != nil || len(notices) == 0 {
		return err
	}
	if role&store.RoleRead == 0 {
		return s.st.MarkSent(ctx, sub.User, notices, s.cfg.Now())
	}
	err = send(ctx, sub.Addr, formatNotices(notices), unsubscribeButtons(notices))
	if err != nil && !errors.Is(err, ErrUnreachable) {
		return err
	}
	return errors.Join(err, s.st.MarkSent(ctx, sub.User, notices, s.cfg.Now()))
}

// formatNotices writes the message for new channels.
func formatNotices(notices []store.Notice) string {
	var b strings.Builder
	b.WriteString("new channels:")
	for _, n := range notices {
		fmt.Fprintf(&b, "\n%s %s %d", noticeLink(n), n.Tags, n.Members)
		if title := oneLine(n.Title); title != "" {
			b.WriteString(" " + title)
		}
	}
	return b.String()
}

// noticeLink is a link to the channel where there is one. It shows no more than search does: the
// invite of a private channel only when search names the channel by it too.
func noticeLink(n store.Notice) string {
	switch {
	case n.Username != "":
		return "https://t.me/" + n.Username
	case n.PeerID == 0 && n.InviteHash != "":
		return "https://t.me/+" + n.InviteHash
	default:
		return refLabel(n.Username, n.InviteHash, n.PeerID)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}
