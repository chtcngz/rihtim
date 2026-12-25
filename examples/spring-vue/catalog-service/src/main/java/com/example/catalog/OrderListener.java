package com.example.catalog;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.kafka.annotation.KafkaListener;
import org.springframework.stereotype.Component;

/** Takes an order's quantity ("productId:quantity") off the product's stock. */
@Component
public class OrderListener {
    private static final Logger log = LoggerFactory.getLogger(OrderListener.class);
    private final ProductRepository products;

    public OrderListener(ProductRepository products) {
        this.products = products;
    }

    @KafkaListener(topics = "orders")
    public void onOrder(String message) {
        String[] parts = message.split(":");
        products.findById(Long.valueOf(parts[0])).ifPresent(p -> {
            p.stock -= Integer.parseInt(parts[1]);
            products.save(p);
            log.info("stock of {} is {}", p.name, p.stock);
        });
    }
}
