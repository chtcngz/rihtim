package com.example.order;

import java.math.BigDecimal;
import java.time.OffsetDateTime;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import org.springframework.jdbc.core.simple.JdbcClient;
import org.springframework.stereotype.Repository;
import org.springframework.transaction.annotation.Transactional;

/** The orders tables, in plain SQL. */
@Repository
public class Orders {
    public record Line(int productId, String name, int quantity, BigDecimal unitPrice) {
        BigDecimal total() {
            return unitPrice.multiply(BigDecimal.valueOf(quantity));
        }
    }

    public record Order(long id, long customerId, String customer, String status, BigDecimal total, String note,
            OffsetDateTime createdAt) {}

    private static final String SELECT = """
            SELECT o.id, o.customer_id, c.full_name AS customer, o.status::text AS status, o.total, o.note, o.created_at
            FROM orders o JOIN customers c ON c.id = o.customer_id
            """;

    private final JdbcClient db;

    public Orders(JdbcClient db) {
        this.db = db;
    }

    public List<Order> list(String status, int page, int size) {
        return db.sql(SELECT + "WHERE :status = '' OR o.status::text = :status ORDER BY o.id DESC LIMIT :size OFFSET :from")
                .param("status", status).param("size", size).param("from", (long) page * size)
                .query(Order.class).list();
    }

    public long count(String status) {
        return db.sql("SELECT count(*) FROM orders WHERE :status = '' OR status::text = :status")
                .param("status", status).query(Long.class).single();
    }

    public Optional<Order> find(long id) {
        return db.sql(SELECT + "WHERE o.id = :id").param("id", id).query(Order.class).optional();
    }

    public List<Line> lines(long id) {
        return db.sql("""
                SELECT i.product_id, p.name, i.quantity, i.unit_price
                FROM order_items i JOIN products p ON p.id = i.product_id WHERE i.order_id = :id ORDER BY i.line
                """).param("id", id).query(Line.class).list();
    }

    public List<Map<String, Object>> payments(long id) {
        return db.sql("""
                SELECT method::text AS method, amount, succeeded, failure_reason AS "failureReason", paid_at AS "paidAt"
                FROM payments WHERE order_id = :id ORDER BY paid_at
                """).param("id", id).query().listOfRows();
    }

    public List<Map<String, Object>> shipments(long id) {
        return db.sql("""
                SELECT carrier, tracking_no AS "trackingNo", status, created_at AS "createdAt", delivered_at AS "deliveredAt"
                FROM shipments WHERE order_id = :id
                """).param("id", id).query().listOfRows();
    }

    @Transactional
    public long create(long customerId, String note, List<Line> lines) {
        BigDecimal total = lines.stream().map(Line::total).reduce(BigDecimal.ZERO, BigDecimal::add);
        long id = db.sql("INSERT INTO orders (customer_id, note, total) VALUES (:customer, :note, :total) RETURNING id")
                .param("customer", customerId).param("note", note).param("total", total).query(Long.class).single();
        for (int i = 0; i < lines.size(); i++) {
            Line line = lines.get(i);
            db.sql("INSERT INTO order_items (order_id, line, product_id, quantity, unit_price) VALUES (?, ?, ?, ?, ?)")
                    .params(id, i + 1, line.productId(), line.quantity(), line.unitPrice()).update();
        }
        return id;
    }

    /** False when the order is not there, or already on its way. */
    public boolean cancel(long id) {
        return db.sql("UPDATE orders SET status = 'cancelled' WHERE id = ? AND status IN ('new', 'paid', 'packed')")
                .param(id).update() == 1;
    }

    public Map<String, Object> summary() {
        Map<String, Object> today = db.sql("""
                SELECT count(*) AS orders, coalesce(sum(total) FILTER (WHERE status <> 'cancelled'), 0) AS revenue
                FROM orders WHERE created_at > now() - interval '24 hours'
                """).query().singleRow();
        List<Map<String, Object>> states = db.sql("""
                SELECT status::text AS status, count(*) AS count FROM orders GROUP BY orders.status ORDER BY orders.status
                """).query().listOfRows();
        return Map.of("last24Hours", today, "byStatus", states);
    }
}
