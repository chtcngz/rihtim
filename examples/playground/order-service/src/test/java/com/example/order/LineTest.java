package com.example.order;

import static org.junit.jupiter.api.Assertions.assertEquals;

import java.math.BigDecimal;
import org.junit.jupiter.api.Test;

class LineTest {
    @Test
    void totalIsPriceTimesQuantity() {
        assertEquals(new BigDecimal("59.70"), new Orders.Line(1, "kettle", 3, new BigDecimal("19.90")).total());
    }
}
