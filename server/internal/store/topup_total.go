package store

import "ai-subscriptions/internal/model"

func topUpTotal(topUps []model.TopUpEntry) float64 {
	total := 0.0
	for _, entry := range topUps {
		total += entry.Amount
	}
	return total
}
