package bookings

import (
	"strings"
	"testing"
	"time"
)

func TestCancellationEmail(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Lisbon")
	b := EmailBooking{
		Customer: "Maria Silva", Tenant: "Barbearia <Central>", Ref: "ABCD2345", Color: "#142C24",
		StartsAt: time.Date(2026, 12, 23, 10, 0, 0, 0, loc), SiteURL: "https://central.vaago.online", TenantPhone: "+351912345678",
	}
	for _, declined := range []bool{true, false} {
		subj, text, html := CancellationEmail(b, loc, declined)
		for name, body := range map[string]string{"texto": text, "html": html} {
			if strings.Contains(body, "calendar") || strings.Contains(body, "calendário") || strings.Contains(body, "Está marcado") {
				t.Errorf("declined=%v %s: parece um e-mail de confirmação:\n%s", declined, name, body)
			}
			if !strings.Contains(body, "ABCD2345") || !strings.Contains(body, "central.vaago.online") {
				t.Errorf("declined=%v %s: falta o código ou a ligação para marcar outra vez", declined, name)
			}
		}
		if strings.Contains(html, "<Central>") || !strings.Contains(html, "&lt;Central&gt;") {
			t.Errorf("o nome da barbearia tem de ser escapado no HTML")
		}
		if declined && !strings.Contains(subj, "Não foi possível confirmar") {
			t.Errorf("assunto da recusa: %q", subj)
		}
		if !declined && !strings.Contains(subj, "cancelada") {
			t.Errorf("assunto do cancelamento: %q", subj)
		}
	}
	if !isShopCancellation(EventDeclined) || !isShopCancellation(EventCancelledByShop) || isShopCancellation("booking_confirmed") || isShopCancellation("reminder_1h") {
		t.Fatal("isShopCancellation classifica mal os eventos")
	}
}
