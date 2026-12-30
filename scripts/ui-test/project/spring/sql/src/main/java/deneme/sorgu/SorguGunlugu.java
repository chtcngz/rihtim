package deneme.sorgu;

import com.p6spy.engine.logging.Category;
import com.p6spy.engine.spy.appender.Slf4JLogger;
import java.util.List;

/** p6spy's log without the queries of the classes the setting names. */
public class SorguGunlugu extends Slf4JLogger {
    static volatile List<String> haric = List.of();

    @Override
    public void logSQL(int connectionId, String now, long elapsed, Category category, String prepared, String sql, String url) {
        boolean out = StackWalker.getInstance().walk(s -> s.anyMatch(f -> haric.stream().anyMatch(f.getClassName()::startsWith)));
        if (!out) super.logSQL(connectionId, now, elapsed, category, prepared, sql, url);
    }
}
