package deneme.siparis;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.boot.SpringApplication;
import org.springframework.boot.actuate.health.Health;
import org.springframework.boot.actuate.health.HealthIndicator;
import org.springframework.boot.autoconfigure.SpringBootApplication;
import org.springframework.boot.context.properties.ConfigurationProperties;
import org.springframework.context.annotation.Bean;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.scheduling.annotation.EnableScheduling;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Component;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RestController;

@SpringBootApplication
@EnableScheduling
@RestController
public class SiparisApplication {
  static final Logger log = LoggerFactory.getLogger(SiparisApplication.class);
  static final Object KILIT = new Object();
  static volatile boolean bozuk;

  final JdbcTemplate db;
  final Ayar ayar;

  SiparisApplication(JdbcTemplate db, Ayar ayar) { this.db = db; this.ayar = ayar; }

  public static void main(String[] args) { SpringApplication.run(SiparisApplication.class, args); }

  @GetMapping("/siparis") String siparis() {
    log.debug("ayrinti: siparis soruldu");
    log.info("siparis listelendi");
    return "adet " + db.queryForObject("select 40 + ?", Integer.class, 2);
  }

  @GetMapping("/ayar") String ayar() { return ayar.selam; }

  @GetMapping("/hata") String hata() { throw new IllegalStateException("bilerek"); }

  @GetMapping("/boz") String boz() { return "" + (bozuk = !bozuk); }

  // One thread holds a lock for two minutes, two others wait for it.
  @GetMapping("/kilitle") String kilitle() throws InterruptedException {
    new Thread(this::tut, "kilit-tutan").start();
    Thread.sleep(300);
    for (int i = 1; i < 3; i++) new Thread(this::tut, "kilit-bekleyen-" + i).start();
    return "kilitlendi";
  }

  void tut() {
    synchronized (KILIT) {
      try { Thread.sleep(120_000); } catch (InterruptedException e) { Thread.currentThread().interrupt(); }
    }
  }

  @Scheduled(fixedRate = 5000) void temizlik() { }

  @Bean HealthIndicator depo() {
    return () -> bozuk ? Health.down().withDetail("neden", "depo kapali").build() : Health.up().build();
  }

  @Component
  @ConfigurationProperties("siparis")
  public static class Ayar {
    volatile String selam;
    String apiPassword;
    public String getSelam() { return selam; }
    public void setSelam(String s) { selam = s; }
    public String getApiPassword() { return apiPassword; }
    public void setApiPassword(String s) { apiPassword = s; }
  }
}
