package fulfillment

import "math"

const earthRadiusKm = 6371.0

// DistanceKm — расстояние между двумя точками по формуле гаверсинусов (в километрах).
func DistanceKm(lat1, lon1, lat2, lon2 float64) float64 {
	const toRad = math.Pi / 180

	dLat := (lat2 - lat1) * toRad
	dLon := (lon2 - lon1) * toRad

	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(lat1*toRad)*math.Cos(lat2*toRad)*math.Sin(dLon/2)*math.Sin(dLon/2)

	return 2 * earthRadiusKm * math.Asin(math.Sqrt(a))
}

// round2 округляет до сотых — NUMERIC(12,2) хранит вместимость и количества с двумя знаками,
// поэтому сравнивать суммы нужно тоже с точностью до копеек, а не до 1e-15.
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// exhausted reports whether a quantity is (almost) zero after float arithmetic on 2-decimal values.
func exhausted(v float64) bool {
	return v <= 0.005
}
