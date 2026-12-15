package service

import "time"

func (s *Service) mailAvailable() bool {
	s.mailMu.Lock()
	defer s.mailMu.Unlock()
	return !s.now().Before(s.mailRetry)
}

// Три сбоя подряд временно останавливают отправку, в том числе по неизвестным адресам.
func (s *Service) mailResult(success bool) {
	s.mailMu.Lock()
	defer s.mailMu.Unlock()

	if success {
		s.mailFailures = 0
		s.mailRetry = time.Time{}
		return
	}

	s.mailFailures++
	if s.mailFailures >= 3 {
		s.mailRetry = s.now().Add(time.Minute)
	}
}
