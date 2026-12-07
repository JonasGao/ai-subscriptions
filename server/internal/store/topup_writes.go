package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"

	"ai-subscriptions/internal/model"
)

var (
	ErrTopUpNotFound        = errors.New("Top-up entry not found")
	ErrSubscriptionNotFound = errors.New("Subscription not found")
	ErrTopUpRecurring       = errors.New("Top-ups are only supported for one-time subscriptions")
)

func (s *Store) CreateTopUp(subscriptionID string, amount float64, occurredAt string) (*model.Subscription, error) {
	if amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return nil, ErrPriceInvalid
	}
	ctx := context.Background()
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var subscriptionType string
		var balance sql.NullFloat64
		if err := tx.QueryRowContext(ctx, "SELECT subscription_type, balance FROM subscriptions WHERE id = ?", subscriptionID).Scan(&subscriptionType, &balance); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrSubscriptionNotFound
			}
			return err
		}
		if subscriptionType != "one-time" {
			return ErrTopUpRecurring
		}
		id := newID()
		if _, err := tx.ExecContext(ctx, "INSERT INTO top_up_entries(id, subscription_id, amount, occurred_at) VALUES(?, ?, ?, ?)", id, subscriptionID, amount, occurredAt); err != nil {
			return fmt.Errorf("insert top-up: %w", err)
		}
		newBalance := amount
		if balance.Valid {
			newBalance += balance.Float64
		}
		if err := updateTopUpAggregate(ctx, tx, subscriptionID, s.nowISO(), &newBalance); err != nil {
			return fmt.Errorf("update subscription top-up total: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.SubscriptionByID(subscriptionID)
}

func (s *Store) UpdateTopUp(subscriptionID, topUpID string, amount float64, occurredAt string) (*model.Subscription, error) {
	if amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		return nil, ErrPriceInvalid
	}
	ctx := context.Background()
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := ensureOneTimeTopUp(ctx, tx, subscriptionID, topUpID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE top_up_entries SET amount = ?, occurred_at = ? WHERE id = ? AND subscription_id = ?", amount, occurredAt, topUpID, subscriptionID); err != nil {
			return fmt.Errorf("update top-up: %w", err)
		}
		if err := updateTopUpAggregate(ctx, tx, subscriptionID, s.nowISO(), nil); err != nil {
			return fmt.Errorf("update subscription top-up total: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.SubscriptionByID(subscriptionID)
}

func (s *Store) DeleteTopUp(subscriptionID, topUpID string) (*model.Subscription, error) {
	ctx := context.Background()
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := ensureOneTimeTopUp(ctx, tx, subscriptionID, topUpID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM top_up_entries WHERE id = ? AND subscription_id = ?", topUpID, subscriptionID); err != nil {
			return fmt.Errorf("delete top-up: %w", err)
		}
		if err := updateTopUpAggregate(ctx, tx, subscriptionID, s.nowISO(), nil); err != nil {
			return fmt.Errorf("update subscription top-up total: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.SubscriptionByID(subscriptionID)
}

func updateTopUpAggregate(
	ctx context.Context,
	tx *sql.Tx,
	subscriptionID string,
	updatedAt string,
	balance *float64,
) error {
	_, err := tx.ExecContext(ctx, `UPDATE subscriptions
		SET price = (
			SELECT COALESCE(SUM(amount), 0)
			FROM top_up_entries
			WHERE subscription_id = ?
		), balance = COALESCE(?, balance), updated_at = ?
		WHERE id = ?`, subscriptionID, nullableFloat(balance), updatedAt, subscriptionID)
	return err
}

func ensureOneTimeTopUp(ctx context.Context, tx *sql.Tx, subscriptionID, topUpID string) error {
	var subscriptionType string
	if err := tx.QueryRowContext(ctx, "SELECT subscription_type FROM subscriptions WHERE id = ?", subscriptionID).Scan(&subscriptionType); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrSubscriptionNotFound
		}
		return err
	}
	if subscriptionType != "one-time" {
		return ErrTopUpRecurring
	}
	var exists int
	if err := tx.QueryRowContext(ctx, "SELECT 1 FROM top_up_entries WHERE id = ? AND subscription_id = ?", topUpID, subscriptionID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTopUpNotFound
		}
		return err
	}
	return nil
}
