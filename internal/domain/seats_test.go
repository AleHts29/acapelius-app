package domain_test

import (
	"testing"

	"github.com/ale-hts/acapelius/internal/domain"
)

func TestSeats(t *testing.T) {
	t.Parallel()

	// Sala de 100: direccion vendio 20 y una cortesia, las coristas
	// vendieron 30 de los 85 que tienen.
	s := domain.Seats{Capacity: 100, Active: 51, RepartoSold: 30, Assigned: 85}
	if s.Outside() != 21 || s.Committed() != 106 || s.Missing() != 6 {
		t.Fatalf("21 por fuera + 85 asignadas = 106, faltan 6: %d %d %d", s.Outside(), s.Committed(), s.Missing())
	}

	entra := domain.Seats{Capacity: 100, Active: 20, Assigned: 80}
	if entra.Missing() != 0 {
		t.Fatalf("20 + 80 entra justo: %d", entra.Missing())
	}
}

func TestSeatsWorsens(t *testing.T) {
	t.Parallel()

	antes := domain.Seats{Capacity: 100, Active: 20, Assigned: 90} // faltan 10
	bajar := antes
	bajar.Assigned = 85
	if domain.Worsens(antes, bajar) {
		t.Fatal("bajar cupos en una funcion pasada tiene que poder hacerse")
	}
	subir := antes
	subir.Assigned = 91
	if !domain.Worsens(antes, subir) {
		t.Fatal("subir cupos sin lugar empeora")
	}
	ok := domain.Seats{Capacity: 100, Active: 20, Assigned: 70}
	mas := ok
	mas.Assigned = 80
	if domain.Worsens(ok, mas) {
		t.Fatal("si entra, no empeora")
	}
}
