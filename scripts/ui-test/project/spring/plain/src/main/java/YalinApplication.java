package deneme.yalin;

import org.springframework.boot.SpringApplication;
import org.springframework.boot.autoconfigure.SpringBootApplication;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RestController;

@SpringBootApplication
@RestController
public class YalinApplication {
  public static void main(String[] args) { SpringApplication.run(YalinApplication.class, args); }

  @GetMapping("/") String selam() { return "yalin"; }
}
