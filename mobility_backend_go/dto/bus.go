package dto

import "encoding/json"

type Bus struct {
	Prefix     string  `json:"prefix"`
	Accessible bool    `json:"accessible"`
	Latitude   float64 `json:"latitude"`
	Longitude  float64 `json:"longitude"`
}

// BusFromProcessor decodes a new DTO so missing or null values take the PHP defaults.
func BusFromProcessor(data []byte) (Bus, error) {
	var bus Bus
	err := json.Unmarshal(data, &bus)
	return bus, err
}
