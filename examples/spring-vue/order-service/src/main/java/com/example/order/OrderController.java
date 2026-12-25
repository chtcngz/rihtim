package com.example.order;

import java.math.BigDecimal;
import java.net.InetAddress;
import java.util.List;
import java.util.Map;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.http.HttpStatus;
import org.springframework.kafka.core.KafkaTemplate;
import org.springframework.web.bind.annotation.DeleteMapping;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.ResponseStatus;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.client.RestClient;

@RestController
@RequestMapping("/api/orders")
public class OrderController {
    record Product(Long id, String name, BigDecimal price, int stock) {}

    record NewOrder(Long productId, int quantity) {}

    private final OrderRepository orders;
    private final KafkaTemplate<String, String> kafka;
    private final RestClient catalog;

    public OrderController(OrderRepository orders, KafkaTemplate<String, String> kafka,
            RestClient.Builder http, @Value("${catalog.url}") String catalogUrl) {
        this.orders = orders;
        this.kafka = kafka;
        this.catalog = http.baseUrl(catalogUrl).build();
    }

    /** Which copy answers, and which copy of catalog-service this one reaches. */
    @GetMapping("/whoami")
    public Map<String, Object> whoami() throws Exception {
        return Map.of("service", "order-service", "host", InetAddress.getLocalHost().getHostName(),
                "catalog", catalog.get().uri("/api/catalog/whoami").retrieve().body(Map.class));
    }

    @GetMapping
    public List<PurchaseOrder> list() {
        return orders.findAll();
    }

    @PostMapping
    @ResponseStatus(HttpStatus.CREATED)
    public PurchaseOrder create(@RequestBody NewOrder in) {
        Product product = catalog.get().uri("/api/catalog/products/{id}", in.productId()).retrieve().body(Product.class);
        PurchaseOrder order = new PurchaseOrder();
        order.productId = product.id();
        order.productName = product.name();
        order.quantity = in.quantity();
        order.total = product.price().multiply(BigDecimal.valueOf(in.quantity()));
        order = orders.save(order);
        kafka.send("orders", order.productId + ":" + order.quantity);
        return order;
    }

    @DeleteMapping("/{id}")
    @ResponseStatus(HttpStatus.NO_CONTENT)
    public void delete(@PathVariable Long id) {
        orders.deleteById(id);
    }
}
