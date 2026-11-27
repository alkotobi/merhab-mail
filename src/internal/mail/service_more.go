package mail

import (
	"context"

	"merhabmail/internal/config"
)

func (s *Service) MoreCached(ctx context.Context, step int) ([]Message, Stats, error) {
	if step < 1 {
		step = config.DefaultLimit
	}
	s.mu.Lock()
	previous := s.limit
	next := previous + step
	if previous < config.MaxLimit && next > config.MaxLimit {
		next = config.MaxLimit
	}
	s.limit = next
	s.mu.Unlock()

	messages, err := s.loadCached(ctx)
	if err != nil {
		s.mu.Lock()
		s.limit = previous
		s.mu.Unlock()
		return nil, Stats{}, err
	}
	return messages, s.Stats(), nil
}
