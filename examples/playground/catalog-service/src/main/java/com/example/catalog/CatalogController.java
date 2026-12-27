package com.example.catalog;

import java.net.InetAddress;
import java.time.Duration;
import java.util.List;
import java.util.Map;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.dao.DataIntegrityViolationException;
import org.springframework.data.domain.Page;
import org.springframework.data.domain.PageRequest;
import org.springframework.data.domain.Sort;
import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.http.HttpStatus;
import org.springframework.web.bind.annotation.DeleteMapping;
import org.springframework.web.bind.annotation.ExceptionHandler;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.PutMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.ResponseStatus;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.server.ResponseStatusException;

@RestController
@RequestMapping("/api/catalog")
public class CatalogController {
    private static final Logger log = LoggerFactory.getLogger(CatalogController.class);

    record Slice<T>(List<T> items, long total) {
        static <T> Slice<T> of(Page<T> page) {
            return new Slice<>(page.getContent(), page.getTotalElements());
        }
    }

    private final ProductRepository products;
    private final CustomerRepository customers;
    private final CategoryRepository categories;
    private final StringRedisTemplate redis;

    public CatalogController(ProductRepository products, CustomerRepository customers, CategoryRepository categories,
            StringRedisTemplate redis) {
        this.products = products;
        this.customers = customers;
        this.categories = categories;
        this.redis = redis;
    }

    /** Which copy answers: the container, or the one in the IDE. */
    @GetMapping("/whoami")
    public Map<String, String> whoami() throws Exception {
        return Map.of("service", "catalog-service", "host", InetAddress.getLocalHost().getHostName());
    }

    @GetMapping("/categories")
    public List<Category> categories() {
        return categories.findAll(Sort.by("id"));
    }

    @GetMapping("/products")
    public Slice<Product> products(@RequestParam(defaultValue = "") String q, @RequestParam(defaultValue = "0") int page,
            @RequestParam(defaultValue = "20") int size) {
        return Slice.of(products.findByNameContainingIgnoreCaseOrSkuContainingIgnoreCase(q, q, newestFirst(page, size)));
    }

    @GetMapping("/products/{id}")
    public Product product(@PathVariable Integer id) {
        Product product = products.findById(id).orElseThrow(() -> new ResponseStatusException(HttpStatus.NOT_FOUND));
        redis.opsForValue().set("product:last-seen:" + id, product.name, Duration.ofMinutes(10));
        log.debug("product {} is read", id);
        return product;
    }

    @PostMapping("/products")
    @ResponseStatus(HttpStatus.CREATED)
    public Product create(@RequestBody Product product) {
        product.id = null;
        return products.save(product);
    }

    @PutMapping("/products/{id}")
    public Product update(@PathVariable Integer id, @RequestBody Product product) {
        product(id);
        product.id = id;
        return products.save(product);
    }

    @DeleteMapping("/products/{id}")
    @ResponseStatus(HttpStatus.NO_CONTENT)
    public void deleteProduct(@PathVariable Integer id) {
        products.deleteById(id);
    }

    @GetMapping("/customers")
    public Slice<Customer> customers(@RequestParam(defaultValue = "") String q, @RequestParam(defaultValue = "0") int page,
            @RequestParam(defaultValue = "20") int size) {
        return Slice.of(customers.findByFullNameContainingIgnoreCaseOrEmailContainingIgnoreCase(q, q, newestFirst(page, size)));
    }

    @PostMapping("/customers")
    @ResponseStatus(HttpStatus.CREATED)
    public Customer create(@RequestBody Customer customer) {
        customer.id = null;
        return customers.save(customer);
    }

    @PutMapping("/customers/{id}")
    public Customer update(@PathVariable Long id, @RequestBody Customer customer) {
        if (!customers.existsById(id)) {
            throw new ResponseStatusException(HttpStatus.NOT_FOUND);
        }
        customer.id = id;
        return customers.save(customer);
    }

    @DeleteMapping("/customers/{id}")
    @ResponseStatus(HttpStatus.NO_CONTENT)
    public void deleteCustomer(@PathVariable Long id) {
        customers.deleteById(id);
    }

    /** A product or customer that has orders cannot go; an e-mail or SKU is used once. */
    @ExceptionHandler(DataIntegrityViolationException.class)
    @ResponseStatus(HttpStatus.CONFLICT)
    public Map<String, String> conflict(DataIntegrityViolationException e) {
        log.warn("refused by the database: {}", e.getMostSpecificCause().getMessage());
        return Map.of("error", "conflict");
    }

    private static PageRequest newestFirst(int page, int size) {
        return PageRequest.of(Math.max(page, 0), Math.clamp(size, 1, 200), Sort.by("id").descending());
    }
}
