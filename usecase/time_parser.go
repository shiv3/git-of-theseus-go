package usecase

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ParseInterval parses a human-readable time interval string and returns seconds
// Supports formats like:
// - "7d" or "7 days" (days)
// - "2w" or "2 weeks" (weeks)
// - "1m" or "1 month" (months - approximated as 30 days)
// - "1y" or "1 year" (years - approximated as 365 days)
// - "604800" (raw seconds for backward compatibility)
// - "2024-01-15" (date - calculates days from today)
func ParseInterval(intervalStr string) (int, error) {
	if intervalStr == "" {
		// Default to 7 days
		return 7 * 24 * 60 * 60, nil
	}

	// Trim whitespace
	intervalStr = strings.TrimSpace(intervalStr)

	// Check if it's a raw number (seconds)
	if seconds, err := strconv.Atoi(intervalStr); err == nil {
		return seconds, nil
	}

	// Check if it's a date (YYYY-MM-DD)
	if matched, _ := regexp.MatchString(`^\d{4}-\d{2}-\d{2}$`, intervalStr); matched {
		targetDate, err := time.Parse("2006-01-02", intervalStr)
		if err != nil {
			return 0, fmt.Errorf("invalid date format: %s", intervalStr)
		}

		// Calculate days from today
		days := int(time.Since(targetDate).Hours() / 24)
		if days < 0 {
			return 0, fmt.Errorf("date cannot be in the future: %s", intervalStr)
		}
		// Convert to seconds
		return days * 24 * 60 * 60, nil
	}

	// Parse duration with unit
	re := regexp.MustCompile(`^(\d+)\s*([dwmyh]|days?|weeks?|months?|years?|hours?)$`)
	matches := re.FindStringSubmatch(strings.ToLower(intervalStr))

	if len(matches) != 3 {
		return 0, fmt.Errorf("invalid interval format: %s (use formats like '7d', '2w', '1m', '1y', or seconds)", intervalStr)
	}

	value, err := strconv.Atoi(matches[1])
	if err != nil {
		return 0, fmt.Errorf("invalid number in interval: %s", matches[1])
	}

	unit := matches[2]

	// Convert to seconds based on unit
	var seconds int
	switch unit {
	case "h", "hour", "hours":
		seconds = value * 60 * 60
	case "d", "day", "days":
		seconds = value * 24 * 60 * 60
	case "w", "week", "weeks":
		seconds = value * 7 * 24 * 60 * 60
	case "m", "month", "months":
		// Approximate as 30 days
		seconds = value * 30 * 24 * 60 * 60
	case "y", "year", "years":
		// Approximate as 365 days
		seconds = value * 365 * 24 * 60 * 60
	default:
		return 0, fmt.Errorf("unknown time unit: %s", unit)
	}

	return seconds, nil
}
