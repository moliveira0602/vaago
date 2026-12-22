package onboarding

import (
	"errors"
	"regexp"
	"strings"
)

var (
	postalPT = regexp.MustCompile(`^\d{4}-\d{3}$`)
	digits   = regexp.MustCompile(`^\d+$`)
)

// NormalizePhone devolve o telefone em E.164. Aceita números portugueses (9 dígitos, com ou sem +351)
// e números internacionais já com prefixo (+ ou 00).
func NormalizePhone(raw string) (string, error) {
	s := strings.NewReplacer(" ", "", ".", "", "-", "", "(", "", ")", "").Replace(strings.TrimSpace(raw))
	if strings.HasPrefix(s, "00") {
		s = "+" + s[2:]
	}
	if strings.HasPrefix(s, "+") {
		if d := s[1:]; digits.MatchString(d) && len(d) >= 8 && len(d) <= 15 && d[0] != '0' {
			// Números portugueses têm sempre 9 dígitos nacionais (2, 3 ou 9 à cabeça).
			if strings.HasPrefix(d, "351") && !(len(d) == 12 && strings.ContainsRune("239", rune(d[3]))) {
				return "", errors.New("telefone português inválido: são 9 dígitos depois de +351")
			}
			return s, nil
		}
		return "", errors.New("telefone inválido")
	}
	if digits.MatchString(s) && len(s) == 9 && strings.ContainsRune("239", rune(s[0])) {
		return "+351" + s, nil
	}
	return "", errors.New("indica um telefone com 9 dígitos (ex.: 912 345 678) ou com indicativo (+351…)")
}

// ValidatePostal aceita vazio ou o formato português 0000-000.
func ValidatePostal(p string) error {
	if p == "" || postalPT.MatchString(p) {
		return nil
	}
	return errors.New("código postal inválido (formato 0000-000)")
}
