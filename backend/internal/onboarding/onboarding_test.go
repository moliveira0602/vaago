package onboarding

import (
	"testing"
	"time"
)

func TestNormalizePhone(t *testing.T) {
	ok := map[string]string{
		"912345678":         "+351912345678",
		"912 345 678":       "+351912345678",
		"+351 912 345 678":  "+351912345678",
		"00351912345678":    "+351912345678",
		"213456789":         "+351213456789",
		"+34 612 345 678":   "+34612345678",
		"(+44) 7700 900123": "+447700900123",
	}
	for in, want := range ok {
		got, err := NormalizePhone(in)
		if err != nil || got != want {
			t.Errorf("%q → %q (%v), esperado %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "abc", "12345", "812345678", "+0123456789", "9123456789", "+351 91234", "912-345-67a", "+" + "1234567890123456"} {
		if got, err := NormalizePhone(bad); err == nil {
			t.Errorf("%q devia ser inválido, devolveu %q", bad, got)
		}
	}
}

func TestValidatePostal(t *testing.T) {
	for _, ok := range []string{"", "1100-060", "4000-001"} {
		if ValidatePostal(ok) != nil {
			t.Errorf("%q devia ser válido", ok)
		}
	}
	for _, bad := range []string{"1100", "1100060", "1100-06", "abcd-efg", "1100-0600"} {
		if ValidatePostal(bad) == nil {
			t.Errorf("%q devia ser inválido", bad)
		}
	}
}

func TestSlugProblem(t *testing.T) {
	for _, ok := range []string{"corte-fino", "abc", "barbearia-2"} {
		if p := slugProblem(ok); p != "" {
			t.Errorf("%q devia ser aceite: %s", ok, p)
		}
	}
	for _, bad := range []string{"", "ab", "-abc", "abc-", "ABC", "a_b", "a.b", "www", "admin", "api", "app", "b", "mail"} {
		if slugProblem(bad) == "" {
			t.Errorf("%q devia ser recusado", bad)
		}
	}
}

func TestWindowLimiter(t *testing.T) {
	w := newWindow(3, 50*time.Millisecond)
	for i := 0; i < 3; i++ {
		if !w.allow("ip") {
			t.Fatalf("tentativa %d devia passar", i+1)
		}
	}
	if w.allow("ip") {
		t.Fatal("a 4.ª tentativa tem de ser recusada")
	}
	if !w.allow("outro") {
		t.Fatal("outra chave não é afetada")
	}
	time.Sleep(60 * time.Millisecond)
	if !w.allow("ip") {
		t.Fatal("depois da janela volta a passar")
	}
}
