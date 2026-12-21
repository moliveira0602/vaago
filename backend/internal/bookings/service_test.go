package bookings

import "testing"

func TestCanTransition(t *testing.T) {
	if !CanTransition("confirmed", "cancelled") {
		t.Fatal("confirmed -> cancelled deveria ser permitido")
	}
	if !CanTransition("confirmed", "checked_in") {
		t.Fatal("confirmed -> checked_in deveria ser permitido")
	}
	if CanTransition("completed", "cancelled") {
		t.Fatal("completed -> cancelled não pode ser permitido")
	}
	if CanTransition("cancelled", "confirmed") {
		t.Fatal("cancelled -> confirmed não pode ser permitido")
	}
}

func TestGenerateReferenceCode(t *testing.T) {
	c1, err := GenerateReferenceCode()
	if err != nil {
		t.Fatalf("GenerateReferenceCode falhou: %v", err)
	}
	c2, err := GenerateReferenceCode()
	if err != nil {
		t.Fatalf("GenerateReferenceCode falhou: %v", err)
	}
	if len(c1) != 11 || c1[:3] != "VG-" {
		t.Fatalf("formato inesperado: %s", c1)
	}
	if c1 == c2 {
		t.Fatalf("códigos consecutivos não devem colidir: %s", c1)
	}
}
