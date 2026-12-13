package account

import (
	"fmt"
	"strconv"
	"time"
)

type Config struct {
	OTPSecret, ConsentText, ConsentVersion     string
	SMTPAddr, SMTPFrom, SMTPUser, SMTPPassword string
	SMTPRequireTLS                             bool
	SessionTTL, LoginLock                      time.Duration
	TrustedProxyCIDR                           string
}

type Error struct {
	Status      int
	Code, Field string
	RetryAfter  int
	Details     map[string]any
}

func (e *Error) Error() string           { return e.Code }
func Fail(status int, code string) error { return &Error{Status: status, Code: code} }
func Invalid(field string) error         { return &Error{Status: 422, Code: "validation_failed", Field: field} }
func Retry(code string, d time.Duration) error {
	return &Error{Status: 429, Code: code, RetryAfter: max(1, int((d+time.Second-1)/time.Second))}
}
func ID(id int64) string { return strconv.FormatInt(id, 10) }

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
type SessionState struct {
	Profile           Profile
	Expires, LastSeen time.Time
	Active, Pending   bool
}
type Account struct {
	ID              int64
	Hash            string
	Active, Pending bool
}
type Code struct {
	Mac                      []byte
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

var ErrMissing = fmt.Errorf("record missing")
