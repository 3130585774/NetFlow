package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
)

func (s *Store) CreateOrder(ctx context.Context, user proto.UserInfo, req proto.CreateOrderRequest, callbackBaseURL string, ttlMinutes int) (proto.OrderInfo, error) {
	if err := req.Validate(); err != nil {
		return proto.OrderInfo{}, err
	}
	var plan proto.PlanInfo
	err := s.QueryRowContext(ctx, `select plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit, price_cents, currency from plans where plan_id = ?`, req.PlanID).
		Scan(&plan.PlanID, &plan.Name, &plan.Days, &plan.TunnelLimit, &plan.MonthlyTrafficMax, &plan.DefaultRateLimit, &plan.PriceCents, &plan.Currency)
	if errors.Is(err, sql.ErrNoRows) {
		return proto.OrderInfo{}, errors.New("plan not found")
	}
	if err != nil {
		return proto.OrderInfo{}, err
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		provider = "mock"
	}
	if plan.Currency == "" {
		plan.Currency = "CNY"
	}
	if ttlMinutes <= 0 {
		ttlMinutes = 30
	}
	now := time.Now().UTC()
	orderID := newID("ord")
	base := strings.TrimRight(strings.TrimSpace(callbackBaseURL), "/")
	if base == "" {
		base = "http://127.0.0.1:18000"
	}
	ord := proto.OrderInfo{
		OrderID:     orderID,
		TenantID:    normalizeTenant(user.TenantID),
		UserID:      user.UserID,
		PlanID:      plan.PlanID,
		AmountCents: plan.PriceCents,
		Currency:    plan.Currency,
		Status:      "pending",
		Provider:    provider,
		PayURL:      fmt.Sprintf("%s/pay/%s?provider=%s", base, orderID, provider),
		ExpiresAt:   now.Add(time.Duration(ttlMinutes) * time.Minute),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	_, err = s.ExecContext(ctx, `insert into orders(order_id, tenant_id, user_id, plan_id, amount_cents, currency, status, provider, pay_url, expires_at, created_at, updated_at) values(?,?,?,?,?,?,?,?,?,?,?,?)`,
		ord.OrderID, ord.TenantID, ord.UserID, ord.PlanID, ord.AmountCents, ord.Currency, ord.Status, ord.Provider, ord.PayURL, nullTime(ord.ExpiresAt), ord.CreatedAt, ord.UpdatedAt)
	return ord, err
}

func (s *Store) ListOrders(ctx context.Context, user *proto.UserInfo) ([]proto.OrderInfo, error) {
	q := `select order_id, tenant_id, user_id, plan_id, amount_cents, currency, status, provider, provider_trade_no, pay_url, paid_at, expires_at, created_at, updated_at from orders where 1=1`
	var args []any
	if user != nil && user.Role != RoleAdmin {
		q += ` and user_id = ? and tenant_id = ?`
		args = append(args, user.UserID, normalizeTenant(user.TenantID))
	}
	q += ` order by created_at desc`
	rows, err := s.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.OrderInfo{}
	for rows.Next() {
		var o proto.OrderInfo
		var paidAt, expAt sql.NullTime
		var createdAt, updatedAt time.Time
		if err := rows.Scan(&o.OrderID, &o.TenantID, &o.UserID, &o.PlanID, &o.AmountCents, &o.Currency, &o.Status, &o.Provider, &o.ProviderTradeNo, &o.PayURL, &paidAt, &expAt, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		o.PaidAt = fromNullTime(paidAt)
		o.ExpiresAt = fromNullTime(expAt)
		o.CreatedAt = createdAt.UTC()
		o.UpdatedAt = updatedAt.UTC()
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) CancelOrder(ctx context.Context, actor proto.UserInfo, orderID string) error {
	now := time.Now().UTC()
	var res sql.Result
	var err error
	if actor.Role == RoleAdmin {
		res, err = s.ExecContext(ctx, `update orders set status = 'canceled', updated_at = ? where order_id = ? and status = 'pending'`, now, orderID)
	} else {
		res, err = s.ExecContext(ctx, `update orders set status = 'canceled', updated_at = ? where order_id = ? and user_id = ? and tenant_id = ? and status = 'pending'`, now, orderID, actor.UserID, normalizeTenant(actor.TenantID))
	}
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errors.New("pending order not found")
	}
	return nil
}

// ApplyPaymentWebhook processes a signed payment provider webhook idempotently,
// fulfilling the user's plan entitlement and recording billing entries inside a
// single transaction.
func (s *Store) ApplyPaymentWebhook(ctx context.Context, provider string, evt proto.PaymentWebhookEvent) (proto.OrderInfo, bool, error) {
	if strings.TrimSpace(evt.OrderID) == "" || strings.TrimSpace(evt.EventType) == "" {
		return proto.OrderInfo{}, false, errors.New("order_id and event_type are required")
	}
	if evt.EventID == "" {
		evt.EventID = fmt.Sprintf("%s:%s:%s", provider, evt.OrderID, evt.EventType)
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.OrderInfo{}, false, err
	}
	defer tx.Rollback()

	var seen int
	if err := tx.QueryRowContext(ctx, `select count(*) from payment_webhook_events where event_id = ?`, evt.EventID).Scan(&seen); err != nil {
		return proto.OrderInfo{}, false, err
	}

	var ord proto.OrderInfo
	var paidAt, expAt sql.NullTime
	var createdAt, updatedAt time.Time
	err = tx.QueryRowContext(ctx, `select order_id, tenant_id, user_id, plan_id, amount_cents, currency, status, provider, provider_trade_no, pay_url, paid_at, expires_at, created_at, updated_at from orders where order_id = ? for update`, evt.OrderID).
		Scan(&ord.OrderID, &ord.TenantID, &ord.UserID, &ord.PlanID, &ord.AmountCents, &ord.Currency, &ord.Status, &ord.Provider, &ord.ProviderTradeNo, &ord.PayURL, &paidAt, &expAt, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return proto.OrderInfo{}, false, errors.New("order not found")
	}
	if err != nil {
		return proto.OrderInfo{}, false, err
	}
	ord.PaidAt = fromNullTime(paidAt)
	ord.ExpiresAt = fromNullTime(expAt)
	ord.CreatedAt = createdAt.UTC()
	ord.UpdatedAt = updatedAt.UTC()

	if seen > 0 {
		return ord, true, nil
	}

	now := time.Now().UTC()
	switch strings.ToLower(strings.TrimSpace(evt.EventType)) {
	case "payment.succeeded":
		if ord.Status == "paid" {
			_, _ = tx.ExecContext(ctx, insertIgnore(`insert into payment_webhook_events(event_id, provider, order_id, event_type, created_at) values(?,?,?,?,?)`, "(event_id)"), evt.EventID, provider, ord.OrderID, evt.EventType, now)
			return ord, true, tx.Commit()
		}
		if ord.Status != "pending" {
			return proto.OrderInfo{}, false, fmt.Errorf("cannot pay order in status %s", ord.Status)
		}
		if evt.AmountCents > 0 && evt.AmountCents != ord.AmountCents {
			return proto.OrderInfo{}, false, errors.New("payment amount mismatch")
		}
		var plan proto.PlanInfo
		if err := tx.QueryRowContext(ctx, `select plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit from plans where plan_id = ?`, ord.PlanID).
			Scan(&plan.PlanID, &plan.Name, &plan.Days, &plan.TunnelLimit, &plan.MonthlyTrafficMax, &plan.DefaultRateLimit); err != nil {
			return proto.OrderInfo{}, false, errors.New("order plan not found")
		}
		if _, err := grantPlanEntitlementTx(ctx, tx, ord.UserID, plan); err != nil {
			return proto.OrderInfo{}, false, err
		}
		paidTime := evt.PaidAt.UTC()
		if paidTime.IsZero() {
			paidTime = now
		}
		ord.Status = "paid"
		ord.ProviderTradeNo = evt.ProviderTradeNo
		ord.PaidAt = paidTime
		ord.UpdatedAt = now
		if _, err := tx.ExecContext(ctx, `update orders set status = ?, provider_trade_no = ?, paid_at = ?, updated_at = ? where order_id = ?`,
			ord.Status, ord.ProviderTradeNo, nullTime(ord.PaidAt), ord.UpdatedAt, ord.OrderID); err != nil {
			return proto.OrderInfo{}, false, err
		}
		if _, err := tx.ExecContext(ctx, `insert into billing_records(record_id, tenant_id, user_id, kind, amount, note, created_at) values(?,?,?,?,?,?,?)`,
			newID("bill"), ord.TenantID, ord.UserID, "order_paid", ord.AmountCents, fmt.Sprintf("order=%s plan=%s provider=%s", ord.OrderID, ord.PlanID, provider), now); err != nil {
			return proto.OrderInfo{}, false, err
		}
	case "payment.failed":
		if ord.Status == "pending" {
			ord.Status = "failed"
			ord.UpdatedAt = now
			if _, err := tx.ExecContext(ctx, `update orders set status = ?, updated_at = ? where order_id = ?`, ord.Status, now, ord.OrderID); err != nil {
				return proto.OrderInfo{}, false, err
			}
		}
	case "payment.refunded":
		if ord.Status == "paid" {
			ord.Status = "refunded"
			ord.UpdatedAt = now
			if _, err := tx.ExecContext(ctx, `update orders set status = ?, updated_at = ? where order_id = ?`, ord.Status, now, ord.OrderID); err != nil {
				return proto.OrderInfo{}, false, err
			}
			if _, err := tx.ExecContext(ctx, `insert into billing_records(record_id, tenant_id, user_id, kind, amount, note, created_at) values(?,?,?,?,?,?,?)`,
				newID("bill"), ord.TenantID, ord.UserID, "order_refunded", -ord.AmountCents, fmt.Sprintf("refund order=%s provider=%s", ord.OrderID, provider), now); err != nil {
				return proto.OrderInfo{}, false, err
			}
		}
	default:
		return proto.OrderInfo{}, false, fmt.Errorf("unsupported webhook event_type %q", evt.EventType)
	}
	if _, err := tx.ExecContext(ctx, insertIgnore(`insert into payment_webhook_events(event_id, provider, order_id, event_type, created_at) values(?,?,?,?,?)`, "(event_id)"), evt.EventID, provider, ord.OrderID, evt.EventType, now); err != nil {
		return proto.OrderInfo{}, false, err
	}
	return ord, false, tx.Commit()
}

func (s *Store) ListBillingRecords(ctx context.Context, user *proto.UserInfo) ([]proto.BillingRecordInfo, error) {
	q := `select record_id, tenant_id, user_id, kind, amount, note, created_at from billing_records where 1=1`
	var args []any
	if user != nil && user.Role != RoleAdmin {
		q += ` and user_id = ? and tenant_id = ?`
		args = append(args, user.UserID, normalizeTenant(user.TenantID))
	}
	q += ` order by created_at desc limit 200`
	rows, err := s.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.BillingRecordInfo{}
	for rows.Next() {
		var b proto.BillingRecordInfo
		var created time.Time
		if err := rows.Scan(&b.RecordID, &b.TenantID, &b.UserID, &b.Kind, &b.Amount, &b.Note, &created); err != nil {
			return nil, err
		}
		b.CreatedAt = created.UTC()
		out = append(out, b)
	}
	return out, rows.Err()
}
