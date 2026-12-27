package com.example.catalog;

import org.springframework.boot.context.properties.ConfigurationProperties;

/** With setters, not a record: such a setting can be changed while the service runs. */
@ConfigurationProperties("shop")
public class ShopProperties {
    private int restockBelow = 20;
    private int restockBy = 250;

    public int getRestockBelow() {
        return restockBelow;
    }

    public void setRestockBelow(int restockBelow) {
        this.restockBelow = restockBelow;
    }

    public int getRestockBy() {
        return restockBy;
    }

    public void setRestockBy(int restockBy) {
        this.restockBy = restockBy;
    }

    /** The stock after a sale: filled up once it falls below the limit. */
    int afterSale(int stock, int sold) {
        int left = stock - sold;
        return left < restockBelow ? left + restockBy : left;
    }
}
