package domain

// Seats: los lugares de una funcion vistos desde el reparto. Una corista solo
// puede vender su cupo si hay lugar para el, asi que el reparto no puede
// prometer mas lugares de los que quedan despues de lo vendido por fuera
// (direccion, cortesias).
type Seats struct {
	Capacity int64
	// Active: entradas vivas de la funcion, vendidas por quien sea.
	Active int64
	// RepartoSold: de las vivas, las vendidas por gente del reparto contra
	// su cupo.
	RepartoSold int64
	// Assigned: los cupos del reparto, cada uno sin bajar de lo vendido.
	Assigned int64
}

// Outside: lugares ocupados por ventas que no salen de ningun cupo.
func (s Seats) Outside() int64 {
	return s.Active - s.RepartoSold
}

// Committed: lugares vendidos por fuera mas los que tiene tomados el reparto.
func (s Seats) Committed() int64 {
	return s.Outside() + s.Assigned
}

// Missing: cuantos lugares faltan para cumplir lo prometido. Cero si entra.
func (s Seats) Missing() int64 {
	return max(s.Committed()-s.Capacity, 0)
}

// Worsens: un cambio que deja la funcion prometiendo mas de lo que tiene y
// encima peor que antes. Bajar cupos en una funcion ya pasada de rosca tiene
// que poder hacerse aunque todavia no alcance.
func Worsens(before, after Seats) bool {
	return after.Missing() > 0 && after.Committed() > before.Committed()
}
