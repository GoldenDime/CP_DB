// Package users описывает учётные записи, доступ к ним и выбор учебной группы.
package users

import "time"

type Config struct {
	OTPSecret, ConsentText, ConsentVersion     string
	SMTPAddr, SMTPFrom, SMTPUser, SMTPPassword string
	SMTPRequireTLS                             bool
	SessionTTL, LoginLock                      time.Duration
	TrustedProxyCIDR                           string
}

type Consent struct {
	Version string `json:"consent_version"`
	Text    string `json:"consent_text"`
}

type Registration struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Code     string `json:"code"`
	FullName string `json:"full_name"`
	Consent  bool   `json:"consent"`
	Version  string `json:"consent_version"`
}

type Credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type Reset struct {
	Email    string `json:"email"`
	Code     string `json:"code"`
	Password string `json:"new_password"`
}

type Onboarding struct {
	Password string `json:"new_password"`
	Consent  bool   `json:"consent"`
	Version  string `json:"consent_version"`
}

type CodeRequest struct {
	Email   string `json:"email"`
	Consent bool   `json:"consent"`
}

type Sent struct {
	NextRetry time.Time `json:"next_retry_at"`
}

type Session struct {
	Token      string    `json:"token"`
	ExpiresAt  time.Time `json:"expires_at"`
	Onboarding bool      `json:"onboarding_required"`
}

type Profile struct {
	ID            int64    `json:"id,string"`
	Email         string   `json:"email"`
	FullName      string   `json:"full_name"`
	Roles         []string `json:"roles"`
	StudentID     *string  `json:"student_id"`
	GroupID       *string  `json:"group_id"`
	TeacherID     *string  `json:"teacher_id"`
	StudentDomain bool     `json:"student_domain"`
}

// SessionState содержит актуальные права и признак незавершённого первого входа.
type SessionState struct {
	Profile           Profile
	Expires, LastSeen time.Time
	Active, Pending   bool
}

type User struct {
	ID              int64
	Hash            string
	Active, Pending bool
}

// В auth_codes для каждой пары почты и назначения хранится один текущий код.
type CodeKey struct {
	Email   string
	Purpose string
}

const (
	RegistrationCode  = "registration"
	PasswordResetCode = "password_reset"
)

// Code хранит только HMAC. Счётчик WindowFailures переживает перевыпуск кода.
type Code struct {
	MAC                      []byte
	Issued, Expires          time.Time
	Consumed                 *time.Time
	Failures, WindowFailures int
	WindowStart, WindowEnd   *time.Time
}

type Faculty struct {
	ID   int     `json:"id,string"`
	Name string  `json:"name"`
	Code *string `json:"mai_code"`
}

type Group struct {
	ID      int    `json:"id,string"`
	Number  string `json:"number"`
	Course  int    `json:"course"`
	Faculty int    `json:"faculty_id,string"`
}

type Enrollment struct {
	StudentID int64 `json:"student_id,string"`
	GroupID   int   `json:"group_id,string"`
}
