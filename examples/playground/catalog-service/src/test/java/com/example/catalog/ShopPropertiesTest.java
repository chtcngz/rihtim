package com.example.catalog;

import static org.junit.jupiter.api.Assertions.assertEquals;

import org.junit.jupiter.api.Test;

class ShopPropertiesTest {
    @Test
    void stockIsFilledUpOnceItFallsBelowTheLimit() {
        ShopProperties shop = new ShopProperties();
        assertEquals(20, shop.afterSale(22, 2));
        assertEquals(269, shop.afterSale(21, 2));
        shop.setRestockBelow(0);
        assertEquals(19, shop.afterSale(21, 2));
    }
}
