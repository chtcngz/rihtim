package com.example.catalog;

import com.fasterxml.jackson.annotation.JsonIgnoreProperties;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.util.List;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.kafka.annotation.KafkaListener;
import org.springframework.kafka.core.KafkaTemplate;
import org.springframework.stereotype.Component;
import org.springframework.transaction.annotation.Transactional;

/** Takes what an order sold off the stock, and tells the new stock on the topic "inventory". */
@Component
public class OrderListener {
    private static final Logger log = LoggerFactory.getLogger(OrderListener.class);

    @JsonIgnoreProperties(ignoreUnknown = true)
    record Item(int productId, int quantity) {}

    @JsonIgnoreProperties(ignoreUnknown = true)
    record Order(long id, List<Item> items) {}

    private final ProductRepository products;
    private final KafkaTemplate<String, String> kafka;
    private final ObjectMapper json;
    private final ShopProperties shop;

    public OrderListener(ProductRepository products, KafkaTemplate<String, String> kafka, ObjectMapper json, ShopProperties shop) {
        this.products = products;
        this.kafka = kafka;
        this.json = json;
        this.shop = shop;
    }

    @KafkaListener(topics = "orders")
    @Transactional
    public void onOrder(String message) throws Exception {
        Order order = json.readValue(message, Order.class);
        for (Item item : order.items()) {
            Product p = products.findById(item.productId()).orElse(null);
            if (p == null) {
                continue;
            }
            int left = shop.afterSale(p.stock, item.quantity());
            if (left > p.stock) {
                log.warn("{} was running out ({} left), restocked to {}", p.sku, p.stock - item.quantity(), left);
            }
            products.setStock(p.id, left);
            kafka.send("inventory", p.sku, json.writeValueAsString(Map.of("sku", p.sku, "stock", left)));
            log.info("order {}: stock of {} is {}", order.id(), p.sku, left);
        }
    }
}
