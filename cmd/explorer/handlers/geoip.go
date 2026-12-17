package handlers

import (
	"net"

	"github.com/oschwald/maxminddb-golang"
)

// OpenGeoIP makes node reports located through a city database in MaxMind's
// .mmdb format (GeoLite2-City, DB-IP City Lite). Without it reporting nodes are
// listed without a place on the map.
func OpenGeoIP(path string) error {
	db, err := maxminddb.Open(path)
	if err != nil {
		return err
	}
	liveBook.mu.Lock()
	liveBook.locate = func(ip string) nodeLocation {
		addr := net.ParseIP(ip)
		if addr == nil {
			return nodeLocation{}
		}
		var rec struct {
			City struct {
				Names map[string]string `maxminddb:"names"`
			} `maxminddb:"city"`
			Country struct {
				ISOCode string `maxminddb:"iso_code"`
			} `maxminddb:"country"`
			Location struct {
				Latitude  float64 `maxminddb:"latitude"`
				Longitude float64 `maxminddb:"longitude"`
			} `maxminddb:"location"`
		}
		if err := db.Lookup(addr, &rec); err != nil || (rec.Location.Latitude == 0 && rec.Location.Longitude == 0) {
			return nodeLocation{}
		}
		return nodeLocation{City: rec.City.Names["en"], Country: rec.Country.ISOCode,
			Lat: rec.Location.Latitude, Lon: rec.Location.Longitude, OK: true}
	}
	liveBook.mu.Unlock()
	return nil
}
