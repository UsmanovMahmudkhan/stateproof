package io.stateproof.commerce;

import org.springframework.beans.factory.annotation.Value;
import org.springframework.http.HttpStatus;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.annotation.Transactional;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.ResponseStatus;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.server.ResponseStatusException;

@RestController
public class RefundController {
    private final JdbcTemplate db;
    private final int refundMultiplier;

    public RefundController(JdbcTemplate db, @Value("${commerce.refund.multiplier:1}") int refundMultiplier) {
        this.db = db;
        this.refundMultiplier = refundMultiplier;
    }

    @PostMapping("/payments/{paymentId}/refunds")
    @ResponseStatus(HttpStatus.CREATED)
    @Transactional
    public Refund create(@PathVariable String paymentId, @RequestBody RefundRequest request) {
        if (request.refundId() == null || !request.refundId().matches("[a-z0-9-]{1,64}")
                || request.amountCents() <= 0 || request.amountCents() > 1_000_000) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "Invalid refund");
        }
        int updated = db.update("""
                UPDATE payments
                SET refunded_cents = refunded_cents + ?
                WHERE payment_id = ? AND refunded_cents + ? <= paid_cents
                """, Math.multiplyExact(request.amountCents(), refundMultiplier),
                paymentId, request.amountCents());
        if (updated == 0) {
            throw new ResponseStatusException(HttpStatus.CONFLICT, "Refund exceeds available payment balance");
        }
        db.update("INSERT INTO refunds (refund_id, payment_id, amount_cents, status) VALUES (?, ?, ?, ?)",
                request.refundId(), paymentId, request.amountCents(), "accepted");
        return new Refund(request.refundId(), paymentId, request.amountCents(), "accepted");
    }

    @GetMapping("/refunds/{refundId}")
    public Refund find(@PathVariable String refundId) {
        return db.query("""
                SELECT refund_id, payment_id, amount_cents, status
                FROM refunds WHERE refund_id = ?
                """, (row, index) -> new Refund(row.getString("refund_id"), row.getString("payment_id"),
                row.getInt("amount_cents"), row.getString("status")), refundId)
                .stream().findFirst()
                .orElseThrow(() -> new ResponseStatusException(HttpStatus.NOT_FOUND, "Refund not found"));
    }

    public record RefundRequest(String refundId, int amountCents) {}
    public record Refund(String refundId, String paymentId, int amountCents, String status) {}
}
