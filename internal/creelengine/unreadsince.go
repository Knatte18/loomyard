// unreadsince.go reads how long a strand has left mail unread.

package creelengine

import "time"

// UnreadSince returns when the oldest mail strand holds unread was sent, zero when it holds none.
func (s *Store) UnreadSince(strand string) (time.Time, error) {
	var oldest time.Time
	err := s.do(func() error {
		for _, msg := range s.state.messages {
			if msg.Holder == strand && msg.Status == StatusUnread && (oldest.IsZero() || msg.Posted.Before(oldest)) {
				oldest = msg.Posted
			}
		}
		return nil
	})
	return oldest, err
}
