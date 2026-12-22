# Rıhtım · Redis geliştirme devri

22 Aralık 2026 · Windows / PowerShell · `main` · HEAD `297aa1a`

## Claude için başlangıç

Kullanıcının önceliği **veri doğruluğu**. Amaç RedisInsight'ın ek kaynak tüketimini azaltırken Redis yönetimini Rıhtım'ın Go ve Wails arayüzüne taşımak. Kullanıcı gelişmiş bağlantılar ve analiz araçları dahil konuşulan özelliklerin tamamını istedi. Geliştirme yerel çalışma ağacında. Sıradaki iş açık riskleri doğrulamak ve bulgulara göre düzeltmek.

**Commit, push veya staging yapılmadı.** Yeni Go, Lua, JS, CSS, test ve belge dosyaları Git'te `??` görünüyor. Yalnızca `git diff` okumak çalışmanın büyük bölümünü kaçırır. Bu klasörde `git status --short --branch` ile başla. Çalışma ağacını koru. Başka bir klona yalnızca HEAD taşınırsa bu geliştirme orada olmayacak.

1. [CLAUDE.md](CLAUDE.md) içindeki test ve CI kurallarını oku.
2. [Risk ve kanıt listesini](docs/redis-review.md) incele. İşaretsiz maddelerde doğrulama eksikleri var.
3. [Uygulanan tasarımı](docs/redis-plan.md) ve [kullanım kılavuzunu](docs/guide.md) oku. Planın sonundaki ilk kapsam ve WATCH önerisi tarihsel. Güncel kod atomik Lua betiği kullanıyor.
4. İlk olarak aşağıdaki hedef değişimi testini ekle. Hata bulursan önce onu yakalayan testi yaz.

## Çalışan özellikler ve giriş noktaları

- Workspace servisinde veya Docker konteyner ayrıntısında **Redis’e göz at**. Docker Exec tam container kimliğiyle çalışır. Redis portunun dışarı açılması gerekmez.
- Sol menüde **Redis**. Doğrudan TCP, ACL, TLS, özel CA, istemci sertifikası, Cluster ve Sentinel seçenekleri bulunur. Kimlik bilgileri oturumluk tutulur.
- String, Hash, List, Set, Sorted Set ve Stream görüntüleme ve düzenleme, TTL, arama, klasörleme, JSON ve Base64 görünümü.
- İstatistikler, yavaş sorgular, örneklem tabanlı bellek analizi, okuma komutlarıyla sınırlı konsol ve Pub/Sub. Yayın ve veri değişiklikleri için Go tarafında onay istenir.
- RedisInsight ve datacc hâlâ kullanılabilir. Kurulu RedisInsight otomatik durdurulmadı veya kaldırılmadı. Kullanıcı bu konuda geçiş kararı vermedi. İki araç birlikte çalışırsa RedisInsight maliyeti sürer.

## Kod haritası

| Dosya | Sorumluluk |
| --- | --- |
| [redis.go](cmd/rihtim-desktop/redis.go) | Wails girişleri, oturum, hedef denetimi, okuma sonrası işlem yetkisi, onay ve audit |
| [redis_tools.go](cmd/rihtim-desktop/redis_tools.go) | Analiz, konsol ve Pub/Sub olayları |
| [redis_exec.go](internal/explorer/redis_exec.go) | Docker Engine bağlantısı, stdin ve çıktı aktarımı |
| [redis_direct.go](internal/explorer/redis_direct.go) | go-redis/v9, TLS, düğüm keşfi, doğrudan okuma ve yazma |
| [redis_read.go](internal/explorer/redis_read.go) ve [redis_read.lua](internal/explorer/redis_read.lua) | SCAN, tür ve TTL, sayfalama, ikili veri aktarımı |
| [redis_change.go](internal/explorer/redis_change.go) ve [redis_change.lua](internal/explorer/redis_change.lua) | Okunan durumun saklanması, girdi doğrulama ve atomik karşılaştırmalı yazma |
| [redis_tools.lua](internal/explorer/redis_tools.lua), [redis_tools.go](internal/explorer/redis_tools.go), [redis_pubsub.go](internal/explorer/redis_pubsub.go) | Tanılama, komut izin listesi, yayın ve abonelik |
| [redis.js](cmd/rihtim-desktop/frontend/redis.js), [redis-tools.js](cmd/rihtim-desktop/frontend/redis-tools.js), [redis.css](cmd/rihtim-desktop/frontend/redis.css) | Gezgin, düzenleyici, bağlantı formu ve araçlar |

Ayrıca `app.go`, `ops.go`, frontend giriş noktaları, çeviriler ve Go bağımlılıkları değişti. İki mevcut testte Windows CRLF satırları normalize edildi. Bunlar `cmd/rihtim-desktop/tests/logs.test.cjs` ve `internal/i18n/i18n_test.go`.

## Korunması gereken davranışlar

- Go tarafındaki oturum, seçilen hedef ve DB ile son okumanın işlem yetkisini birlikte kontrol eder. Workspace ve Docker context değişimi eski oturumu geçersiz kılar. Geç dönen arayüz yanıtları yeni seçime uygulanmamalı.
- Oluşturma mevcut değeri ezmemeli. Güncelleme anahtarın mutlak bitiş zamanını korumalı. Süresi dolmuş anahtarı yeniden oluşturmamalı. Kayıt sırasında sunucu kimliği, tür, içerik ve süre kontrol edilir. Koleksiyonda sayfa dışındaki değişiklikler de DUMP çıktısı üzerinden denetlenir.
- Kopan bağlantıdaki yazma otomatik tekrarlanmaz. Belirsiz sonuçta kullanıcıya mevcut değeri yeniden okut. Komut konsolundan onaysız veri değişikliğine izin verme.
- Anahtar listesi 2.000 kayıt veya 2 MiB kodlanmış adla sınırlı. String düzenleme en fazla 64 KiB tam metinle, koleksiyon düzenleme en fazla 4.096 öğe ve 1 MiB sınırıyla çalışır. List içinde aynı değerin belirsiz orta kopyasının silinmesi reddedilir. Stream kayıtları eklenebilir ve silinebilir.
- Cluster görünümü seçilen birincil düğümde DB 0'ı gösterir. Bellek analizi en fazla 5.000 anahtarı örnekler. Docker aboneliği beş dakika ile sınırlı. Bunları kullanıcıya tüm küme toplamı veya kesintisiz izleme gibi sunma.

## Sıradaki doğrulamalar

1. **Hedef değişimi ve veri bütünlüğü.** İki workspace'te aynı servis, DB ve anahtar adını farklı değerlerle hazırla. Düzenleyici açıkken workspace değiştir, container'ı aynı adla yenile ve eski isteği yeniden gönder. İki hedefi bağımsız okuyup hiçbirine yanlış yazma yapılmadığını göster. Aynı deneyi Sentinel lider değişimi ve Cluster slot taşıması sırasında, özellikle onay ile yazma arasında tekrarla.
2. **Gelişmiş bağlantılar.** Gerçek uzak SSH Docker motoru, istemci sertifikasını zorunlu tutan Redis ve çok düğümlü Cluster ile sınama açık. Önceki testte uzak Docker için HTTPS test sunucusu, Cluster için tek birincil düğüm kullanıldı. TLS güvenilmeyen CA reddi test edildi. Wails testinde işletim sistemi onayının yanıtı otomatik verildi.
3. **Bellek ve CPU.** Uzun süreli açma, kapama, tarama ve abonelik döngülerinde heap, WebView2, goroutine, Redis bağlantıları ve Docker exec süreçlerini izle. Çok büyük tekil koleksiyon elemanlarında Lua boyut kontrolünden önce sunucu belleği artabilir. Gerekirse sunucu tarafı okumayı sınırla.
4. **Eş yük karşılaştırması.** Aynı veri kümesi ve işlemlerle RedisInsight + tarayıcı ve Rıhtım + WebView2 maliyetlerini ölç. Redis sunucusu ile Docker maliyetlerini ayrı kaydet. Açık maddeler için kanıtları [redis-review.md](docs/redis-review.md) içine işle.
5. **Yayın kararı.** Windows dışında macOS ve Linux doğrulaması yapılmadı. Mevcut eklentilerin kaldırılması veya varsayılanın değiştirilmesi ayrı karardır.

## Test ve derleme

Repo kökünde PowerShell kullan. Go PATH'te bulunmuyorsa ilk satır bu makinedeki kurulumu ekler. Redis entegrasyon testleri Docker Desktop, yerelde `redis:7-alpine` ve bazı senaryolarda geçici localhost portları kullanır. Wails testi Windows WebView2 ister. Kullanıcı verisi üzerinde yazma testi yapma.

```powershell
$env:Path = "C:\Program Files\Go\bin;" + $env:Path
go mod verify
go vet ./internal/... ./cmd/rihtim ./cmd/rihtim-desktop ./tools/...
go test ./internal/... ./cmd/rihtim ./cmd/rihtim-desktop ./tools/...
node --test 'cmd/rihtim-desktop/tests/*.test.cjs'
go test -tags e2e ./internal/explorer -run TestRedis -count=1 -v
$env:RIHTIM_REDIS_PERF = "1"
go test -tags production,redisui ./cmd/rihtim-desktop -run TestRedisWindow -count=1 -timeout 100s -v
go build -tags production -ldflags="-H windowsgui" -o bin/rihtim-redis.exe ./cmd/rihtim-desktop
git diff --check
```

`-short` Redis entegrasyon testindeki 100 bin anahtarlık bölümü atlar. Normal `go test` özel etiketli Docker ve Wails senaryolarını çalıştırmaz. Ek tarayıcı kontrolü [redis-smoke.html](cmd/rihtim-desktop/tests/redis-smoke.html) üzerinden sahte Wails yanıtlarıyla yapılabilir.

## Son bilinen sonuç

Go testleri, vet, modül doğrulaması, 28 Node testi, Redis entegrasyonu ve Wails senaryosu geçti. 100.000 anahtarın tamamı 1.245 sayfada 47,82 saniyede doğrulandı. Son Docker aboneliği zaman aşımı düzenlemesinden sonra kısa Redis entegrasyonu ve standart testler tekrar geçti. Windows çıktısı [bin/rihtim-redis.exe](bin/rihtim-redis.exe) yerelde mevcut ve Git tarafından yok sayılıyor.

Genişletilmiş Wails testinde başlangıç 312,1 MiB, araçlar kullanıldıktan sonra 360,1 MiB, 50 yeniden açma sonrası kapalı durumda 371,4 MiB ölçüldü. RedisInsight boşta medyanı ayrı bir Docker ölçümünde 118,6 MiB idi. **Bu sayılardan net tasarruf yüzdesi çıkarılamaz.** Uzun dönem bellek davranışı henüz doğrulanmadı.
