package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrValidation = errors.New("validation")

type Profile struct {
	DisplayName string   `json:"displayName"`
	BirthDate   string   `json:"birthDate"`
	Interests   []string `json:"interests"`
	Age         int      `json:"age"`
	Zodiac      string   `json:"zodiac"`
	Exists      bool     `json:"exists"`
}

func ParseDate(s string) (time.Time, error) {
	t, e := time.Parse("2006-01-02", s)
	if e != nil || t.Format("2006-01-02") != s {
		return time.Time{}, ErrValidation
	}
	return t, nil
}
func AgeAt(birth, now time.Time) int {
	a := now.Year() - birth.Year()
	if now.Month() < birth.Month() || (now.Month() == birth.Month() && now.Day() < birth.Day()) {
		a--
	}
	return a
}
func Zodiac(t time.Time) string {
	m, d := int(t.Month()), t.Day()
	switch {
	case (m == 3 && d >= 21) || (m == 4 && d <= 19):
		return "Овен"
	case (m == 4 && d >= 20) || (m == 5 && d <= 20):
		return "Телец"
	case (m == 5 && d >= 21) || (m == 6 && d <= 20):
		return "Близнецы"
	case (m == 6 && d >= 21) || (m == 7 && d <= 22):
		return "Рак"
	case (m == 7 && d >= 23) || (m == 8 && d <= 22):
		return "Лев"
	case (m == 8 && d >= 23) || (m == 9 && d <= 22):
		return "Дева"
	case (m == 9 && d >= 23) || (m == 10 && d <= 22):
		return "Весы"
	case (m == 10 && d >= 23) || (m == 11 && d <= 21):
		return "Скорпион"
	case (m == 11 && d >= 22) || (m == 12 && d <= 21):
		return "Стрелец"
	case (m == 12 && d >= 22) || (m == 1 && d <= 19):
		return "Козерог"
	case (m == 1 && d >= 20) || (m == 2 && d <= 18):
		return "Водолей"
	default:
		return "Рыбы"
	}
}
func validateProfile(p Profile, now time.Time) (Profile, error) {
	b, err := ParseDate(p.BirthDate)
	if err != nil {
		return p, fmt.Errorf("укажите корректную дату рождения")
	}
	if b.After(now) {
		return p, fmt.Errorf("дата рождения не может быть в будущем")
	}
	p.DisplayName = strings.TrimSpace(p.DisplayName)
	if len([]rune(p.DisplayName)) > 60 {
		return p, fmt.Errorf("имя должно содержать не более 60 символов")
	}
	seen := map[string]bool{}
	clean := make([]string, 0, len(p.Interests))
	for _, v := range p.Interests {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if len([]rune(v)) > 40 {
			return p, fmt.Errorf("интерес должен содержать не более 40 символов")
		}
		k := strings.ToLower(v)
		if !seen[k] {
			seen[k] = true
			clean = append(clean, v)
		}
	}
	if len(clean) > 20 {
		return p, fmt.Errorf("можно выбрать не более 20 интересов")
	}
	p.Interests = clean
	p.Age = AgeAt(b, now)
	p.Zodiac = Zodiac(b)
	p.Exists = true
	return p, nil
}
func encodeInterests(v []string) string { b, _ := json.Marshal(v); return string(b) }
