package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/mail"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	d "github.com/goldendime/it_project/backend/internal/accounts/admin/pkg"
	a "github.com/goldendime/it_project/backend/internal/accounts/pkg"
)

var (
	domainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	namePattern   = regexp.MustCompile(`^[А-Яа-яЁёA-Za-z -]{2,150}$`)
)

func reasonValue(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || utf8.RuneCountInString(v) > 300 || strings.ContainsAny(v, "@\r\n\x00") {
		return "", a.Invalid("reason")
	}
	return v, nil
}
func (s *Service) write(ctx context.Context, actor int64, reason string, fn func(Tx) error) error {
	return s.db.Within(ctx, actor, reason, func(tx Tx) error {
		ok, err := tx.ActorIsAdmin(ctx, actor)
		if err != nil {
			return err
		}
		if !ok {
			return a.Fail(403, "forbidden")
		}
		return fn(tx)
	})
}
func (s *Service) List(ctx context.Context, actor int64, kind string, f d.Filter) (d.Rows, error) {
	if f.Limit < 1 || f.Limit > 100 || f.Offset < 0 || len(f.Search) > 255 || len(f.Table) > 63 || len(f.Record) > 100 ||
		(f.Action != "" && f.Action != "INSERT" && f.Action != "UPDATE" && f.Action != "DELETE") {
		return nil, a.Invalid("filter")
	}
	var rows d.Rows
	err := s.write(ctx, actor, "", func(tx Tx) error {
		var err error
		rows, err = tx.List(ctx, kind, f)
		return err
	})
	return rows, err
}
func (s *Service) Role(ctx context.Context, actor, id int64, role string, assign bool) error {
	if role != "shop" && role != "teacher" {
		return a.Fail(403, "forbidden")
	}
	return s.write(ctx, actor, "", func(tx Tx) error {
		user, err := tx.LockUser(ctx, id)
		if err != nil {
			return err
		}
		if assign && !user.Active {
			return a.Fail(409, "account_disabled")
		}
		if !assign && role == "teacher" {
			if err = tx.Detach(ctx, id); err != nil {
				return err
			}
		}
		return tx.SetRole(ctx, id, role, assign)
	})
}
func (s *Service) CreateTeacher(ctx context.Context, actor int64, in d.NewTeacher) (d.Provisioned, error) {
	var out d.Provisioned
	email := strings.ToLower(strings.TrimSpace(in.Email))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 255 || strings.ContainsAny(email, "\r\n") {
		return out, a.Invalid("email")
	}
	name := strings.TrimSpace(in.Name)
	if !namePattern.MatchString(name) || strings.Trim(name, " -") == "" {
		return out, a.Invalid("full_name")
	}
	if in.GUID == "" || len(in.GUID) > 50 {
		return out, a.Invalid("teacher_guid")
	}
	temp, hash, err := s.passwords.Temporary(ctx)
	if err != nil {
		return out, err
	}
	err = s.write(ctx, actor, "", func(tx Tx) error {
		t, err := tx.LockGUID(ctx, in.GUID)
		if err != nil {
			return err
		}
		out = d.Provisioned{TeacherID: t.ID}
		if t.UserID != 0 {
			u, err := tx.LockUser(ctx, t.UserID)
			if err != nil {
				return err
			}
			if !u.Active || !u.Teacher || u.Email != email {
				return a.Fail(409, "teacher_already_linked")
			}
			out.UserID = t.UserID
			return nil
		}
		id, err := tx.AddTeacherUser(ctx, email, hash, name)
		if err != nil {
			return err
		}
		if err = tx.SetRole(ctx, id, "teacher", true); err != nil {
			return err
		}
		if err = tx.Attach(ctx, t.ID, id); err != nil {
			return err
		}
		out.UserID = id
		out.Password = temp
		return nil
	})
	return out, err
}
func (s *Service) Bind(ctx context.Context, actor, teacher, id int64, reason string) error {
	reason, err := reasonValue(reason)
	if err != nil {
		return err
	}
	if id <= 0 {
		return a.Invalid("user_id")
	}
	return s.write(ctx, actor, reason, func(tx Tx) error {
		u, err := tx.LockUser(ctx, id)
		if err != nil {
			return err
		}
		if !u.Active || !u.Teacher {
			return a.Fail(409, "teacher_role_required")
		}
		t, err := tx.LockTeacher(ctx, teacher)
		if err != nil {
			return err
		}
		if t.UserID == id {
			return nil
		}
		if t.UserID != 0 {
			return a.Fail(409, "teacher_already_linked")
		}
		return tx.Attach(ctx, teacher, id)
	})
}
func (s *Service) TemporaryPassword(ctx context.Context, actor, teacher int64, reason string) (d.Provisioned, error) {
	var out d.Provisioned
	reason, err := reasonValue(reason)
	if err != nil {
		return out, err
	}
	temp, hash, err := s.passwords.Temporary(ctx)
	if err != nil {
		return out, err
	}
	err = s.write(ctx, actor, reason, func(tx Tx) error {
		t, err := tx.LockTeacher(ctx, teacher)
		if err != nil {
			return err
		}
		if t.UserID == 0 {
			return a.Fail(409, "teacher_not_linked")
		}
		u, err := tx.LockUser(ctx, t.UserID)
		if err != nil {
			return err
		}
		if !u.Active || !u.Teacher {
			return a.Fail(403, "account_disabled")
		}
		if !u.Pending {
			return a.Fail(409, "onboarding_completed")
		}
		if err = tx.ReplacePassword(ctx, u.ID, hash); err != nil {
			return err
		}
		if err = tx.Revoke(ctx, u.ID); err != nil {
			return err
		}
		out = d.Provisioned{UserID: u.ID, TeacherID: t.ID, Password: temp}
		return nil
	})
	return out, err
}
func (s *Service) Parameter(ctx context.Context, actor int64, code, value string) error {
	if len(value) > 255 {
		return a.Invalid("value")
	}
	switch code {
	case "email_domains":
		seen := map[string]bool{}
		for _, d := range strings.Split(value, ",") {
			if !domainPattern.MatchString(d) || seen[d] {
				return a.Invalid("value")
			}
			seen[d] = true
		}
	case "points_per_lesson", "return_days", "code_window_minutes":
		n, err := strconv.Atoi(value)
		if err != nil || strconv.Itoa(n) != value {
			return a.Invalid("value")
		}
		if code == "points_per_lesson" && (n < 1 || n > 9999) || code == "return_days" && (n < 0 || n > 999) || code == "code_window_minutes" && (n < 1 || n > 60) {
			return a.Invalid("value")
		}
	default:
		return a.Invalid("code")
	}
	return s.write(ctx, actor, "", func(tx Tx) error { return tx.SetParameter(ctx, code, value, actor) })
}
func (s *Service) Move(ctx context.Context, actor, id int64, group int, reason string) error {
	reason, err := reasonValue(reason)
	if err != nil {
		return err
	}
	if group <= 0 {
		return a.Invalid("group_id")
	}
	return s.write(ctx, actor, reason, func(tx Tx) error {
		if err := tx.LockRoster(ctx); err != nil {
			return err
		}
		return tx.MoveStudent(ctx, id, group)
	})
}
func (s *Service) Deactivate(ctx context.Context, actor, id int64, reason string) error {
	reason, err := reasonValue(reason)
	if err != nil {
		return err
	}
	return s.write(ctx, actor, reason, func(tx Tx) error {
		if err := tx.LockRoster(ctx); err != nil {
			return err
		}
		if _, err := tx.LockUser(ctx, id); err != nil {
			return err
		}
		if err := tx.Disable(ctx, id); err != nil {
			return err
		}
		return tx.Revoke(ctx, id)
	})
}
func (s *Service) Anonymize(ctx context.Context, actor, id int64, reason string) error {
	reason, err := reasonValue(reason)
	if err != nil {
		return err
	}
	return s.write(ctx, actor, reason, func(tx Tx) error {
		u, err := tx.LockUser(ctx, id)
		if err != nil {
			return err
		}
		if u.Active {
			return a.Fail(409, "account_active")
		}
		// Lower-case random ASCII address preserves its uniqueness and the schema's email constraint.
		if strings.HasSuffix(u.Email, "@anonymized.invalid") {
			return nil
		}
		var b [20]byte
		if _, err = rand.Read(b[:]); err != nil {
			return err
		}
		return tx.Anonymize(ctx, id, hex.EncodeToString(b[:])+"@anonymized.invalid", "Удалённый пользователь")
	})
}
func (s *Service) Promote(ctx context.Context, actor int64, mapping []d.GroupChange, reason string) error {
	reason, err := reasonValue(reason)
	if err != nil {
		return err
	}
	if len(mapping) == 0 || len(mapping) > 3000 {
		return a.Invalid("mapping")
	}
	order := slices.Clone(mapping)
	sort.Slice(order, func(i, j int) bool { return order[i].ID < order[j].ID })
	names := map[string]bool{}
	for i, c := range order {
		if c.ID <= 0 || i > 0 && order[i-1].ID == c.ID || names[c.NewNumber] || strings.TrimSpace(c.OldNumber) == "" || strings.TrimSpace(c.NewNumber) == "" || utf8.RuneCountInString(c.NewNumber) > 30 || c.OldCourse < 1 || c.OldCourse > 6 || c.NewCourse < 1 || c.NewCourse > 6 {
			return a.Invalid("mapping")
		}
		names[c.NewNumber] = true
	}
	return s.write(ctx, actor, reason, func(tx Tx) error {
		var changed []d.GroupChange
		for _, c := range order {
			current, err := tx.LockGroup(ctx, c.ID)
			if err != nil {
				return err
			}
			if current.Number == c.NewNumber && current.Course == c.NewCourse {
				continue
			}
			if current.Number != c.OldNumber || current.Course != c.OldCourse {
				return a.Fail(409, "group_mapping_conflict")
			}
			changed = append(changed, c)
		}
		// Unique numbers are checked immediately. Free the old numbers before assigning
		// final values so a mapping can contain chains or exchange two group numbers.
		for _, c := range changed {
			var b [12]byte
			if _, err := rand.Read(b[:]); err != nil {
				return err
			}
			if err := tx.RenameGroup(ctx, c.ID, "~"+hex.EncodeToString(b[:]), c.OldCourse); err != nil {
				return err
			}
		}
		for _, c := range changed {
			if err := tx.RenameGroup(ctx, c.ID, c.NewNumber, c.NewCourse); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *Service) Slot(ctx context.Context, actor int64, slot d.Slot, create bool) error {
	start, err := time.Parse("15:04", slot.Start)
	if err != nil {
		return a.Invalid("starts_at")
	}
	end, err := time.Parse("15:04", slot.End)
	if err != nil || !end.After(start) {
		return a.Invalid("ends_at")
	}
	if slot.Number < 1 || slot.Number > 10 {
		return a.Invalid("slot_no")
	}
	return s.write(ctx, actor, "", func(tx Tx) error {
		exists, err := tx.LockSlot(ctx, slot.Number)
		if err != nil {
			return err
		}
		if create && exists {
			return a.Fail(409, "slot_exists")
		}
		if !create && !exists {
			return a.ErrMissing
		}
		if exists {
			used, err := tx.SlotUsed(ctx, slot.Number)
			if err != nil {
				return err
			}
			if used {
				return a.Fail(409, "slot_in_use")
			}
		}
		return tx.SaveSlot(ctx, slot, create)
	})
}
