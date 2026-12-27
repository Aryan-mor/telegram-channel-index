package service

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/Aryan-mor/telegram-channel-index/internal/store"
)

// notify runs one round and returns what each chat got. A chat listed in fail gets that error.
func notify(s *Service, fail map[string]error) (map[string][]string, error) {
	sent := map[string][]string{}
	err := s.Notify(context.Background(), func(_ context.Context, addr, text string, _ [][]Button) error {
		if err := fail[addr]; err != nil {
			return err
		}
		sent[addr] = append(sent[addr], text)
		return nil
	})
	return sent, err
}

func addChannel(t *testing.T, st *store.Store, name string, tags ...string) store.Channel {
	t.Helper()
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	ch, err := st.Submit(ctx, name, "", 1, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddTags(ctx, ch.ID, 1, tags, now); err != nil {
		t.Fatal(err)
	}
	return ch
}

func goLive(t *testing.T, st *store.Store, ch store.Channel) {
	t.Helper()
	now := time.Unix(1_700_000_000, 0)
	r := store.Report{PeerID: 100 + ch.ID, Username: ch.Username, Title: "T", Members: 5, HasPost: true, LastPost: now.Unix()}
	if err := st.MarkLive(context.Background(), ch.ID, r, now); err != nil {
		t.Fatal(err)
	}
}

func TestSubscribeCommands(t *testing.T) {
	s, _ := newTest(t, Config{})
	person := From{ID: 5}
	for text, want := range map[string]string{"/subscribe": "none", "/subscribe cooking": "no", "/unsubscribe news": "no"} {
		if got := one(t, s.ask(text, person)); got != want {
			t.Errorf("%s: %q", text, got)
		}
	}
	if got := one(t, s.ask("/subscribe #News", person)); got != "ok news" {
		t.Fatal(got)
	}
	s.ask("/subscribe film", person)
	if got := one(t, s.ask("/subscribe", person)); got != "movie\nnews" {
		t.Fatal(got)
	}
	if got := one(t, s.ask("/unsubscribe movie", person)); got != "ok" {
		t.Fatal(got)
	}
	if a := s.ask("/unsubscribe", person); a != nil {
		t.Fatalf("no tag %#v", a)
	}
}

func TestSubscribersHearAboutEachNewChannelOnce(t *testing.T) {
	s, st := newTest(t, Config{})
	old := addChannel(t, st, "oldchannel", "news")
	goLive(t, st, old)
	s.ask("/subscribe news", From{ID: 5})
	s.ask("/subscribe movie", From{ID: 5})
	s.ask("/subscribe movie", From{ID: 6, IsBot: true, Username: "some_bot"})

	fresh := addChannel(t, st, "freshchannel", "movie", "news")
	if sent, err := notify(s, nil); err != nil || len(sent) != 0 {
		t.Fatalf("told about a pending channel: %v %v", sent, err)
	}
	goLive(t, st, fresh)
	sent, err := notify(s, nil)
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]string{
		"5":         "new channels:\nhttps://t.me/freshchannel movie news 5 T",
		"@some_bot": "new channels:\nhttps://t.me/freshchannel movie 5 T",
	} {
		if got := sent[addr]; len(got) != 1 || got[0] != want {
			t.Errorf("%s got %q, want %q", addr, got, want)
		}
	}

	// Another tag on an old channel announces it only to those who follow that tag.
	s.ask("/tag @oldchannel news", From{ID: 7})
	if sent, _ := notify(s, nil); len(sent) != 0 {
		t.Fatalf("an existing tag announced an old channel: %v", sent)
	}
	s.ask("/tag @oldchannel movie", From{ID: 7})
	sent, _ = notify(s, nil)
	want := "new channels:\nhttps://t.me/oldchannel movie news 5 T"
	if len(sent["@some_bot"]) != 1 || len(sent["5"]) != 1 || sent["5"][0] != want {
		t.Fatalf("new tag on a live channel: %v", sent)
	}
	s.ask("/tag @freshchannel meme", From{ID: 7})
	if sent, _ := notify(s, nil); len(sent) != 0 {
		t.Fatalf("announced twice: %v", sent)
	}
}

func TestHiddenUnsubscribedAndBannedGetNothing(t *testing.T) {
	s, st := newTest(t, Config{})
	for _, id := range []int64{5, 6, 7} {
		s.ask("/subscribe news", From{ID: id})
	}
	hidden := addChannel(t, st, "hiddenchannel", "news")
	goLive(t, st, hidden)
	s.ask("/hide @hiddenchannel", From{ID: 1})
	if sent, err := notify(s, nil); err != nil || len(sent) != 0 {
		t.Fatalf("hidden: %v %v", sent, err)
	}
	ch := addChannel(t, st, "freshchannel", "news")
	goLive(t, st, ch)
	s.ask("/unsubscribe news", From{ID: 5})
	s.ask("/deny 6", From{ID: 1})
	sent, err := notify(s, nil)
	if err != nil || len(sent) != 1 || len(sent["7"]) != 1 {
		t.Fatalf("sent %v, err %v", sent, err)
	}
}

func TestFailedSends(t *testing.T) {
	s, st := newTest(t, Config{})
	s.ask("/subscribe news", From{ID: 5})
	s.ask("/subscribe news", From{ID: 6})
	goLive(t, st, addChannel(t, st, "channelone", "news"))

	sent, err := notify(s, map[string]error{"5": errors.New("network down")})
	if err == nil || len(sent["6"]) != 1 {
		t.Fatalf("first round: %v %v", sent, err)
	}
	if sent, err = notify(s, nil); err != nil || len(sent) != 1 || len(sent["5"]) != 1 {
		t.Fatalf("retry: %v %v", sent, err)
	}

	goLive(t, st, addChannel(t, st, "channeltwo", "news"))
	if _, err = notify(s, map[string]error{"5": ErrUnreachable}); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("unreachable: %v", err)
	}
	if sent, _ = notify(s, nil); len(sent) != 0 {
		t.Fatalf("dropped batch came back: %v", sent)
	}
	if got := one(t, s.ask("/subscribe", From{ID: 5})); got != "news" {
		t.Fatalf("subscription lost: %q", got)
	}
}

func TestNoticesComeInPages(t *testing.T) {
	s, st := newTest(t, Config{})
	s.ask("/subscribe news", From{ID: 5})
	for i := 0; i <= pageSize; i++ {
		goLive(t, st, addChannel(t, st, "chan"+strconv.Itoa(i+10000), "news"))
	}
	for round, want := range []int{1, 1, 0} {
		sent, err := notify(s, nil)
		if err != nil || len(sent["5"]) != want {
			t.Fatalf("round %d: %v %v", round, sent, err)
		}
	}
}

func TestInviteOnlyChannelIsSentAsALink(t *testing.T) {
	s, st := newTest(t, Config{PrivateLinks: true})
	s.ask("/subscribe news", From{ID: 5})
	s.ask("/add t.me/+abcdefghij news", From{ID: 9})
	ctx := context.Background()
	ch, ok, err := st.Find(ctx, "", "abcdefghij", 0)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	// The checker does not join, so an invite preview carries no channel id.
	if err := st.MarkLive(ctx, ch.ID, store.Report{Title: "T", Members: 5}, time.Unix(1_700_000_000, 0)); err != nil {
		t.Fatal(err)
	}
	sent, err := notify(s, nil)
	want := "new channels:\nhttps://t.me/+abcdefghij news 5 T"
	if err != nil || len(sent["5"]) != 1 || sent["5"][0] != want {
		t.Fatalf("sent %v, err %v", sent, err)
	}
}

func TestNoticeButtonsUnsubscribe(t *testing.T) {
	s, st := newTest(t, Config{})
	person := From{ID: 5}
	for _, tag := range []string{"news", "movie", "anime"} {
		s.ask("/subscribe "+tag, person)
	}
	goLive(t, st, addChannel(t, st, "channelone", "news", "movie"))
	goLive(t, st, addChannel(t, st, "channeltwo", "news"))
	var rows [][]Button
	err := s.Notify(context.Background(), func(_ context.Context, _, _ string, r [][]Button) error {
		rows = r
		return nil
	})
	// One button for each followed tag in the notice, once. anime brought nothing.
	if err != nil || len(rows) != 2 || rows[0][0] != (Button{"Unsubscribe movie", "unsub:movie"}) || rows[1][0] != (Button{"Unsubscribe news", "unsub:news"}) {
		t.Fatalf("buttons %v, err %v", rows, err)
	}
	press := func(data string) string {
		return oneAnswer(t, s.Handle(context.Background(), Incoming{From: person, ChatID: 5, CallbackID: "c", CallbackData: data}))
	}
	if got := press(rows[1][0].Data); got != "ok" {
		t.Fatal(got)
	}
	if got := press(rows[1][0].Data); got != "no" {
		t.Fatalf("second press: %q", got)
	}
	if got := press("unsub:"); got != "no" {
		t.Fatalf("empty tag: %q", got)
	}
	if got := one(t, s.ask("/subscribe", person)); got != "anime\nmovie" {
		t.Fatal(got)
	}
}
