package com.example.catalog;

import org.springframework.data.domain.Page;
import org.springframework.data.domain.Pageable;
import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Modifying;
import org.springframework.data.jpa.repository.Query;

public interface ProductRepository extends JpaRepository<Product, Integer> {
    Page<Product> findByNameContainingIgnoreCaseOrSkuContainingIgnoreCase(String name, String sku, Pageable page);

    /** One statement, so a product edited meanwhile keeps its other fields. */
    @Modifying
    @Query("update Product p set p.stock = :stock where p.id = :id")
    void setStock(Integer id, int stock);
}
