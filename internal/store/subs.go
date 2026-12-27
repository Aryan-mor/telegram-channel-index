package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Subscriber is a sender with channels waiting to be announced.
type Subscriber struct {
	User int64
	// Addr is the chat the notice goes to: a numeric id, or "@name" for a bot.
	Addr string
}

// Notice is one channel to announce. Tags are its tags that the subscriber follows.
type Notice struct {
	Channel
	Tags string
}

// Subscribe stores a tag for a sender. Subscribing twice is not an error.
func (s *Store) Subscribe(ctx context.Context, user int64, tag, addr string) error {
	if _, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO subs(user_id, tag, addr) VALUES(?,?,?)`, user, tag, addr); err != nil {
		return err
	}
	// A bot may have been renamed since its last subscription.
	_, err := s.db.ExecContext(ctx, `UPDATE subs SET addr=? WHERE user_id=?`, addr, user)
	return err
}

// Unsubscribe removes one tag and the waiting notices that no other tag of the sender covers.
// It reports whether the tag was there.
func (s *Store) Unsubscribe(ctx context.Context, user int64, tag string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM subs WHERE user_id=? AND tag=?`, user, tag)
	if err != nil {
		return false, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM queue WHERE user_id=? AND sent=0 AND NOT EXISTS(
		SELECT 1 FROM channel_tags t JOIN subs s ON s.tag=t.tag
		WHERE s.user_id=queue.user_id AND t.channel_id=queue.channel_id)`, user)
	return true, err
}

// Subscriptions lists the tags a sender follows.
func (s *Store) Subscriptions(ctx context.Context, user int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT tag FROM subs WHERE user_id=? ORDER BY tag`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// queueNotices queues a channel for every sender who follows one of its tags, or only the given
// tag when it is not empty. It does nothing until the channel is live. A channel is queued once
// per sender.
//
// shortcut: sent rows stay as the record of what was announced; prune old ones if the table grows.
func queueNotices(ctx context.Context, tx *sql.Tx, channelID int64, tag string) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO queue(user_id, channel_id)
		SELECT s.user_id, c.id FROM channels c
		JOIN channel_tags t ON t.channel_id=c.id
		JOIN subs s ON s.tag=t.tag
		WHERE c.id=? AND c.state=? AND (?='' OR t.tag=?)`, channelID, StateLive, tag, tag)
	return err
}

// Waiting returns the senders that have a live channel to be told about.
func (s *Store) Waiting(ctx context.Context) ([]Subscriber, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT s.user_id, s.addr FROM subs s
		JOIN queue q ON q.user_id=s.user_id AND q.sent=0
		JOIN channels c ON c.id=q.channel_id AND c.state=?`, StateLive)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subscriber
	for rows.Next() {
		var sub Subscriber
		if err := rows.Scan(&sub.User, &sub.Addr); err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

// Unsent returns the oldest channels a sender has not been told about. A channel that was hidden
// or lost the followed tag while it waited is left out.
func (s *Store) Unsent(ctx context.Context, user int64, limit int) ([]Notice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, IFNULL(c.peer_id,0), IFNULL(c.username,''),
		IFNULL(c.invite_hash,''), c.title, c.members, GROUP_CONCAT(t.tag, ' ' ORDER BY t.tag)
		FROM queue q
		JOIN channels c ON c.id=q.channel_id AND c.state=?
		JOIN channel_tags t ON t.channel_id=c.id
		JOIN subs s ON s.user_id=q.user_id AND s.tag=t.tag
		WHERE q.user_id=? AND q.sent=0
		GROUP BY c.id ORDER BY c.id LIMIT ?`, StateLive, user, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Notice
	for rows.Next() {
		var n Notice
		if err := rows.Scan(&n.ID, &n.PeerID, &n.Username, &n.InviteHash, &n.Title, &n.Members, &n.Tags); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// MarkSent records that a sender was told about these channels.
func (s *Store) MarkSent(ctx context.Context, user int64, notices []Notice, now time.Time) error {
	if len(notices) == 0 {
		return nil
	}
	args := []any{now.Unix(), user}
	for _, n := range notices {
		args = append(args, n.ID)
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(notices)), ",")
	_, err := s.db.ExecContext(ctx,
		`UPDATE queue SET sent=? WHERE user_id=? AND channel_id IN (`+marks+`)`, args...)
	return err
}
