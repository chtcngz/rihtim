package com.example.order;

import com.fasterxml.jackson.core.JsonProcessingException;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.math.BigDecimal;
import java.net.InetAddress;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.dao.DataIntegrityViolationException;
import org.springframework.http.HttpStatus;
import org.springframework.kafka.core.KafkaTemplate;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.ResponseStatus;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.client.HttpClientErrorException;
import org.springframework.web.client.RestClient;
import org.springframework.web.server.ResponseStatusException;

@RestController
@RequestMapping("/api/orders")
public class OrderController {
    private static final Logger log = LoggerFactory.getLogger(OrderController.class);

    record Product(int id, String name, BigDecimal price, int stock) {}

    record NewItem(int productId, int quantity) {}

    record NewOrder(long customerId, String note, List<NewItem> items) {}

    private final Orders orders;
    private final KafkaTemplate<String, String> kafka;
    private final ObjectMapper json;
    private final RestClient catalog;

    public OrderController(Orders orders, KafkaTemplate<String, String> kafka, ObjectMapper json, RestClient.Builder http,
            @Value("${catalog.url}") String catalogUrl) {
        this.orders = orders;
        this.kafka = kafka;
        this.json = json;
        this.catalog = http.baseUrl(catalogUrl).build();
    }

    /** For the container's health check: only that this service answers, whatever the others do. */
    @GetMapping("/health")
    public Map<String, String> health() {
        return Map.of("status", "UP");
    }

    /** Which copy answers, and which copy of catalog-service this one reaches. */
    @GetMapping("/whoami")
    public Map<String, Object> whoami() throws Exception {
        return Map.of("service", "order-service", "host", InetAddress.getLocalHost().getHostName(),
                "catalog", catalog.get().uri("/api/catalog/whoami").retrieve().body(Map.class));
    }

    @GetMapping
    public Map<String, Object> list(@RequestParam(defaultValue = "") String status, @RequestParam(defaultValue = "0") int page,
            @RequestParam(defaultValue = "20") int size) {
        return Map.of("items", orders.list(status, Math.max(page, 0), Math.clamp(size, 1, 200)), "total", orders.count(status));
    }

    @GetMapping("/summary")
    public Map<String, Object> summary() {
        return orders.summary();
    }

    @GetMapping("/{id}")
    public Map<String, Object> get(@PathVariable long id) {
        Orders.Order order = orders.find(id).orElseThrow(() -> new ResponseStatusException(HttpStatus.NOT_FOUND));
        return Map.of("order", order, "items", orders.lines(id), "payments", orders.payments(id), "shipments", orders.shipments(id));
    }

    @PostMapping
    @ResponseStatus(HttpStatus.CREATED)
    public Map<String, Object> create(@RequestBody NewOrder in) throws JsonProcessingException {
        if (in.items() == null || in.items().isEmpty() || in.items().stream().anyMatch(i -> i.quantity() < 1)) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "an order needs items");
        }
        List<Orders.Line> lines = new ArrayList<>();
        for (NewItem item : in.items()) {
            Product product = product(item.productId());
            lines.add(new Orders.Line(product.id(), product.name(), item.quantity(), product.price()));
        }
        long id;
        try {
            id = orders.create(in.customerId(), in.note(), lines);
        } catch (DataIntegrityViolationException e) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "no such customer");
        }
        BigDecimal total = lines.stream().map(Orders.Line::total).reduce(BigDecimal.ZERO, BigDecimal::add);
        // Sent once the order is committed: who reads the message finds the order in the database.
        kafka.send("orders", String.valueOf(id), json.writeValueAsString(
                Map.of("id", id, "customerId", in.customerId(), "total", total, "items", in.items())));
        log.info("order {} of customer {}: {} items, {}", id, in.customerId(), lines.size(), total);
        return Map.of("id", id, "total", total);
    }

    @PostMapping("/{id}/cancel")
    @ResponseStatus(HttpStatus.NO_CONTENT)
    public void cancel(@PathVariable long id) {
        if (!orders.cancel(id)) {
            throw new ResponseStatusException(HttpStatus.CONFLICT, "not there, or already on its way");
        }
        log.info("order {} is cancelled", id);
    }

    private Product product(int id) {
        try {
            return catalog.get().uri("/api/catalog/products/{id}", id).retrieve().body(Product.class);
        } catch (HttpClientErrorException.NotFound e) {
            throw new ResponseStatusException(HttpStatus.BAD_REQUEST, "no such product: " + id);
        }
    }
}
