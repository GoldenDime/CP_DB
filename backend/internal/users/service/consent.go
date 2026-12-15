package service

import users "github.com/goldendime/it_project/backend/internal/users/model"

// Consent возвращает актуальный текст. Клиент подтверждает именно показанную версию.
func (s *Service) Consent() users.Consent {
	return users.Consent{Version: s.cfg.ConsentVersion, Text: s.cfg.ConsentText}
}

func (s *Service) checkConsent(accepted bool, version string) error {
	if !accepted {
		return &users.Error{Code: "consent_required"}
	}
	if version != s.cfg.ConsentVersion {
		return &users.Error{Code: "consent_version_changed", CurrentVersion: s.cfg.ConsentVersion}
	}

	return nil
}
