package services

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var decimalNumber = regexp.MustCompile(`^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func etaNumber(value any, numericStrings bool) (float64, bool) {
	var number float64
	switch value := value.(type) {
	case int:
		number = float64(value)
	case int16:
		number = float64(value)
	case int32:
		number = float64(value)
	case int64:
		number = float64(value)
	case float64:
		number = value
	case float32:
		number = float64(value)
	case json.Number:
		var err error
		number, err = value.Float64()
		if err != nil {
			return 0, false
		}
	case string:
		text := strings.Trim(value, " \t\r\n\v\f")
		if !numericStrings || !decimalNumber.MatchString(text) {
			return 0, false
		}
		number, _ = strconv.ParseFloat(text, 64)
	default:
		return 0, false
	}
	return number, !math.IsInf(number, 0) && !math.IsNaN(number)
}

func etaInteger(value any) (int64, bool) {
	switch value := value.(type) {
	case int:
		return int64(value), true
	case int16:
		return int64(value), true
	case int32:
		return int64(value), true
	case int64:
		return value, true
	case json.Number:
		number, err := value.Int64()
		return number, err == nil
	default:
		return 0, false
	}
}

func sameETAIdentity(left, right any) bool {
	a, aInt := etaInteger(left)
	b, bInt := etaInteger(right)
	if aInt || bInt {
		return aInt && bInt && a == b
	}
	text, textOK := left.(string)
	other, otherOK := right.(string)
	return (left == nil && right == nil) || (textOK && otherOK && text == other)
}

func etaText(value any) string {
	text, _ := value.(string)
	return text
}

func etaMap(value any) map[string]any {
	record, _ := value.(map[string]any)
	return record
}

func etaRecords(value any) ([]map[string]any, bool) {
	switch items := value.(type) {
	case []map[string]any:
		return items, true
	case []any:
		records := make([]map[string]any, 0, len(items))
		for _, item := range items {
			records = append(records, etaMap(item))
		}
		return records, true
	default:
		return nil, false
	}
}

func nullableETAValue[T any](value *T) any {
	if value == nil {
		return nil
	}
	return *value
}

func predictionETARecord(eta PredictionETA) map[string]any {
	record := map[string]any{
		"status": eta.Status, "source": eta.Source, "reason": nullableETAValue(eta.Reason),
		"reference_stop_code":  nullableETAValue(eta.ReferenceStopCode),
		"predicted_arrival_at": nullableETAValue(eta.PredictedArrivalAt),
		"eta_seconds":          nullableETAValue(eta.ETASeconds), "eta_minutes": nullableETAValue(eta.ETAMinutes),
		"observed_at": nullableETAValue(eta.ObservedAt),
	}
	if eta.DiagnosticReason != nil {
		record["diagnostic_reason"] = *eta.DiagnosticReason
	}
	return record
}
