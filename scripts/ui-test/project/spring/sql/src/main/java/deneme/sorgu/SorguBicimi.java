package deneme.sorgu;

import com.p6spy.engine.spy.appender.MessageFormattingStrategy;

/** A format of the project's own: in one line, with who asked and without the address. */
public class SorguBicimi implements MessageFormattingStrategy {
    @Override
    public String formatMessage(int connectionId, String now, long elapsed, String category, String prepared, String sql, String url) {
        String who = StackWalker.getInstance().walk(s -> s.filter(f -> f.getClassName().endsWith("Deposu")).findFirst())
            .map(f -> " | at %s(%s:%d)".formatted(f.getMethodName(), f.getFileName(), f.getLineNumber())).orElse("");
        return elapsed + "ms | " + category + " | connection " + connectionId + who + (sql == null || sql.isEmpty() ? "" : " | " + sql.replaceAll("\\s+", " "));
    }
}
