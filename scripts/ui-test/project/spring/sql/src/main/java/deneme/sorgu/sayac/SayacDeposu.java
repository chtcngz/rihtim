package deneme.sorgu.sayac;

import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.stereotype.Repository;

@Repository
public class SayacDeposu {
    private final JdbcTemplate db;

    SayacDeposu(JdbcTemplate db) {
        this.db = db;
    }

    public long say() {
        return db.queryForObject("select count(*) from siparis", Long.class);
    }
}
