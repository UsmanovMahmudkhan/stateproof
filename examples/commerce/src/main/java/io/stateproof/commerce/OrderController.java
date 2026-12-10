package io.stateproof.commerce;

import org.springframework.beans.factory.annotation.Value;
import org.springframework.http.HttpStatus;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.jdbc.core.RowMapper;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.ResponseStatus;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.server.ResponseStatusException;

@RestController
public class OrderController {
    private static final RowMapper<Order> ORDER_ROW = (row, index) ->
            new Order(row.getString("id"), row.getInt("total_cents"));

    private final JdbcTemplate db;
    private final String orderPrefix;

    public OrderController(JdbcTemplate db, @Value("${commerce.order.prefix:order-}") String orderPrefix) {
        this.db = db;
        this.orderPrefix = orderPrefix;
    }

    @PostMapping("/orders")
    @ResponseStatus(HttpStatus.CREATED)
    public Order create(@RequestBody OrderRequest request) {
        if (request.totalCents() <= 0 || request.totalCents() > 1_000_000) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "Invalid order total");
        }
        return db.queryForObject("""
                INSERT INTO orders (id, total_cents) VALUES (? || nextval('order_numbers'), ?)
                RETURNING id, total_cents
                """, ORDER_ROW, orderPrefix, request.totalCents());
    }

    @GetMapping("/orders/{id}")
    public Order find(@PathVariable String id) {
        return db.query("SELECT id, total_cents FROM orders WHERE id = ?", ORDER_ROW, id)
                .stream().findFirst()
                .orElseThrow(() -> new ResponseStatusException(HttpStatus.NOT_FOUND, "Order not found"));
    }

    public record OrderRequest(int totalCents) {}
    public record Order(String id, int totalCents) {}
}
