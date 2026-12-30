package deneme.sorgu;

import deneme.sorgu.sayac.SayacDeposu;
import jakarta.annotation.PostConstruct;
import java.util.List;
import org.springframework.boot.SpringApplication;
import org.springframework.boot.autoconfigure.SpringBootApplication;
import org.springframework.boot.context.properties.ConfigurationProperties;
import org.springframework.boot.context.properties.EnableConfigurationProperties;
import org.springframework.cloud.context.scope.refresh.RefreshScopeRefreshedEvent;
import org.springframework.context.event.EventListener;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RestController;

/** Its p6spy is there and off, and its own setting names the classes whose queries are not logged. */
@SpringBootApplication
@EnableConfigurationProperties(SorguApplication.Ayar.class)
@RestController
public class SorguApplication {
    @ConfigurationProperties("deneme.p6spy")
    public static class Ayar {
        private List<String> excludedClassPrefixes = List.of();

        public List<String> getExcludedClassPrefixes() {
            return excludedClassPrefixes;
        }

        public void setExcludedClassPrefixes(List<String> list) {
            excludedClassPrefixes = list == null ? List.of() : List.copyOf(list);
        }
    }

    private final Ayar ayar;
    private final MusteriDeposu musteriler;
    private final SayacDeposu sayac;

    SorguApplication(Ayar ayar, MusteriDeposu musteriler, SayacDeposu sayac) {
        this.ayar = ayar;
        this.musteriler = musteriler;
        this.sayac = sayac;
    }

    @PostConstruct
    @EventListener(RefreshScopeRefreshedEvent.class)
    void uygula() {
        SorguGunlugu.haric = ayar.getExcludedClassPrefixes();
    }

    @GetMapping("/")
    String sor() {
        return "musteri " + musteriler.adi(7) + ", siparis " + sayac.say();
    }

    @GetMapping("/haric")
    List<String> haric() {
        return SorguGunlugu.haric;
    }

    @GetMapping("/yaz")
    int yaz() {
        return musteriler.dokun(7);
    }

    @GetMapping("/hata")
    int hata() {
        return musteriler.ayni(7);
    }

    public static void main(String[] args) {
        SpringApplication.run(SorguApplication.class, args);
    }
}
