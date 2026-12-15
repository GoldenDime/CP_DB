// Package source разбирает расписание МАИ с сайта или из файла.
package source

import (
	"bytes"
	"context"
	"crypto/md5" // МАИ именует файлы расписания по MD5 номера группы.
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	a "github.com/goldendime/it_project/backend/internal/academic/model"
	"golang.org/x/sync/errgroup"
)

const maxScheduleBytes = 32 << 20

type Source struct {
	URL       string
	Faculties []string
	Client    *http.Client
	RetryBase time.Duration
}

type group struct {
	Name     string          `json:"name"`
	Faculty  string          `json:"fac"`
	Code     string          `json:"faculty_code"`
	Course   json.RawMessage `json:"course"`
	Schedule json.RawMessage `json:"schedule"`
}

type pair struct {
	Start  string                     `json:"time_start"`
	End    string                     `json:"time_end"`
	Lector map[string]string          `json:"lector"`
	Type   map[string]json.RawMessage `json:"type"`
	Room   json.RawMessage            `json:"room"`
}

func (s Source) read(ctx context.Context, url string) ([]byte, error) {
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	var last error
	for attempt := 0; attempt < 4; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			return nil, err
		}

		res, err := client.Do(req)
		if err == nil {
			data, readErr := io.ReadAll(io.LimitReader(res.Body, maxScheduleBytes+1))
			_ = res.Body.Close()
			switch {
			case res.StatusCode != 200:
				err = fmt.Errorf("upstream status %d", res.StatusCode)
			case readErr != nil:
				err = readErr
			case len(data) > maxScheduleBytes:
				err = errors.New("upstream file too large")
			default:
				return data, nil
			}
		}

		last = err
		if attempt < 3 {
			base := s.RetryBase
			if base == 0 {
				base = 2 * time.Second
			}

			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(base << attempt):
			}
		}
	}

	return nil, last
}

func (s Source) Load(ctx context.Context, file string) (a.Schedule, error) {
	var groups []group
	base := strings.TrimRight(s.URL, "/")
	if base == "" {
		base = "https://public.mai.ru/schedule/data"
	}
	if file == "" {
		data, err := s.read(ctx, base+"/groups.json")
		if err != nil {
			return a.Schedule{}, err
		}

		if err = json.Unmarshal(data, &groups); err != nil || groups == nil {
			return a.Schedule{}, errors.New("invalid group catalog")
		}
	} else {
		f, err := os.Open(file)
		if err != nil {
			return a.Schedule{}, err
		}

		defer func() { _ = f.Close() }()

		data, err := io.ReadAll(io.LimitReader(f, 128<<20+1))
		if err != nil {
			return a.Schedule{}, err
		}
		if len(data) > 128<<20 {
			return a.Schedule{}, errors.New("schedule fixture too large")
		}

		var doc struct {
			Source string  `json:"source"`
			Groups []group `json:"groups"`
		}

		if err = json.Unmarshal(data, &doc); err != nil || doc.Source == "" || doc.Groups == nil {
			return a.Schedule{}, errors.New("invalid file envelope")
		}

		groups = doc.Groups
	}

	var out a.Schedule
	var mu sync.Mutex
	seen := map[string]bool{}
	selected := make([]group, 0, len(groups))
	for _, g := range groups {
		if len(s.Faculties) > 0 && !slices.Contains(s.Faculties, g.Faculty) && !slices.Contains(s.Faculties, g.Code) {
			continue
		}
		if seen[g.Name] {
			return a.Schedule{}, errors.New("duplicate group number")
		}

		seen[g.Name] = true
		selected = append(selected, g)
	}

	work, ctx := errgroup.WithContext(ctx)
	work.SetLimit(4)
	for _, g := range selected {
		work.Go(func() error {
			if err := ctx.Err(); err != nil {
				return err
			}

			course, err := strconv.Atoi(strings.Trim(string(g.Course), "\""))
			if err != nil || course < 1 || course > 6 || strings.TrimSpace(g.Name) == "" || strings.TrimSpace(g.Faculty) == "" {
				return errors.New("invalid group fields")
			}

			data := g.Schedule
			if file == "" {
				data, err = s.read(ctx, fmt.Sprintf("%s/%x.json", base, md5.Sum([]byte(g.Name))))
				if err != nil {
					return err
				}
			}

			lessons, err := parse(g.Name, data)
			if err != nil {
				return err
			}

			mu.Lock()
			out.Groups = append(out.Groups, a.Group{Number: g.Name, Faculty: g.Faculty, FacultyCode: g.Code, Course: course})
			out.Lessons = append(out.Lessons, lessons...)
			mu.Unlock()
			return nil
		})
	}

	if err := work.Wait(); err != nil {
		return a.Schedule{}, err
	}

	sort.Slice(out.Groups, func(i, j int) bool { return out.Groups[i].Number < out.Groups[j].Number })
	return out, nil
}

func dateKey(s string) (time.Time, error) {
	for _, layout := range []string{"02.01.2006", time.DateOnly} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}

	return time.Time{}, errors.New("invalid day key")
}

func clock(s string) (string, error) {
	for _, layout := range []string{"15:04:05", "15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Format("15:04:05"), nil
		}
	}

	return "", errors.New("invalid lesson time")
}

func parse(number string, data []byte) ([]a.ScheduledLesson, error) {
	var schedule map[string]json.RawMessage
	if err := json.Unmarshal(data, &schedule); err != nil {
		return nil, errors.New("invalid schedule document")
	}

	var name string
	if err := json.Unmarshal(schedule["group"], &name); err != nil || name != number {
		return nil, errors.New("schedule group mismatch")
	}

	delete(schedule, "group")
	var out []a.ScheduledLesson
	for key, raw := range schedule {
		date, err := dateKey(key)
		if err != nil {
			return nil, err
		}

		var day struct {
			Pairs map[string]map[string]pair `json:"pairs"`
		}
		if err = json.Unmarshal(raw, &day); err != nil || day.Pairs == nil {
			return nil, errors.New("invalid day pairs")
		}

		for slot, subjects := range day.Pairs {
			if subjects == nil {
				return nil, errors.New("missing subjects")
			}

			for subject, p := range subjects {
				start, e1 := clock(p.Start)
				end, e2 := clock(p.End)
				slotTime, e3 := clock(slot)
				if e1 != nil || e2 != nil || e3 != nil || slotTime != start || end <= start {
					return nil, errors.New("invalid pair times")
				}
				if len(p.Lector) != 1 || len(p.Type) != 1 {
					return nil, errors.New("a lesson must have exactly one teacher and type")
				}

				row := a.ScheduledLesson{Date: date.Format(time.DateOnly), Start: start, End: end, Group: number, Subject: strings.Join(strings.Fields(subject), " ")}
				if row.Subject == "" {
					return nil, errors.New("empty subject")
				}

				for id, name := range p.Lector {
					row.Teacher = id
					row.TeacherName = strings.TrimSpace(name)
				}

				if row.Teacher == "" || row.TeacherName == "" {
					return nil, errors.New("empty teacher identity")
				}

				for kind := range p.Type {
					row.Kind = map[string]string{"ЛК": "lecture", "ПЗ": "practice", "ЛР": "lab"}[strings.ToUpper(kind)]
				}

				var rooms map[string]string
				if !bytes.Equal(bytes.TrimSpace(p.Room), []byte("[]")) && p.Room != nil {
					if err = json.Unmarshal(p.Room, &rooms); err != nil {
						return nil, errors.New("invalid room map")
					}
				}

				var names []string
				for _, room := range rooms {
					if r := strings.TrimSpace(room); r != "" {
						names = append(names, r)
					}
				}

				sort.Strings(names)
				row.Room = strings.Join(names, ", ")
				out = append(out, row)
			}
		}
	}

	return out, nil
}
