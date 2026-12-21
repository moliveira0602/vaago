package security

import "testing"

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword("barbearia-segura-2026")
	if err != nil {
		t.Fatalf("HashPassword falhou: %v", err)
	}
	ok, err := VerifyPassword("barbearia-segura-2026", hash)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword deveria retornar true, obteve ok=%v err=%v", ok, err)
	}
	wrong, err := VerifyPassword("outra-password", hash)
	if err != nil || wrong {
		t.Fatalf("VerifyPassword deveria rejeitar password errada")
	}
}

func TestValidatePushEndpoint(t *testing.T) {
	valid := "https://fcm.googleapis.com/fcm/send/abc123"
	if err := ValidatePushEndpoint(valid); err != nil {
		t.Fatalf("esperava endpoint válido, obteve: %v", err)
	}

	invalid := []string{
		"http://fcm.googleapis.com/fcm/send/abc",
		"https://localhost/push",
		"https://127.0.0.1/push",
		"https://10.0.0.5/push",
		"https://169.254.169.254/latest/meta-data",
		"https://fcm.googleapis.com:8443/push",
		"https://user:password@fcm.googleapis.com/push",
		"https://localhost./push",
		"https://100.64.0.1/push",
	}
	for _, u := range invalid {
		if err := ValidatePushEndpoint(u); err == nil {
			t.Fatalf("esperava erro SSRF para %s", u)
		}
	}
}
