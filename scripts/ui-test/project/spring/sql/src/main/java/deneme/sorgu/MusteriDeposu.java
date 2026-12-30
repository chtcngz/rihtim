package deneme.sorgu;

import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.stereotype.Repository;

@Repository
public class MusteriDeposu {
    private final JdbcTemplate db;

    MusteriDeposu(JdbcTemplate db) {
        this.db = db;
    }

    public String adi(int id) {
        return db.queryForObject("""
            select ad
              from musteri
             where id = ? and ad <> ?""", String.class, id, "it's");
    }

    public int dokun(int id) {
        return db.update("update musteri set aktif = true where id = ?", id);
    }

    /** The id is there already: the database refuses it. */
    public int ayni(int id) {
        return db.update("insert into musteri (id, ad) values (?, ?)", id, "ikinci");
    }
}
