# Redis arayüzü: bağımsız inceleme notu

22 Aralık 2026 · `feat/redis` dalı · temel commit `297aa1a`

[handover.md](../handover.md) geliştirme başındaki durumu anlatır. Oradaki "Sıradaki doğrulamalar" ve "Son bilinen sonuç" bölümleri eskidir, güncel durum buradadır. Kod haritası ve "Korunması gereken davranışlar" geçerlidir.

**Değişikliklerin tamamı için `git diff 297aa1a...feat/redis` çalıştır.** Öncelik veri doğruluğu. Kullanıcı verisi üzerinde yazma testi yapma.

## Öncelikli noktalar

1. [redis_change.lua](../internal/explorer/redis_change.lua): karşılaştırma ile yazma arasındaki sıra. Hash alanının kendi süresi korunurken üç yazma komutu çalışır, diğer işlemlerde tek komut vardır.
2. [redis_direct.go](../internal/explorer/redis_direct.go): `Apply` ve `directError`. Hangi hata "belirsiz", hangisi "hiçbir şey değişmedi" sayılıyor?
3. [redis.go](../cmd/rihtim-desktop/redis.go): `changeRedis`. Onay açıkken hedef, oturum ve yetki denetimi.
4. [client.go](../internal/docker/client.go): SSH sunucu anahtarı seçimi ve paylaşılan bağlantının kapatılması. Redis dışındaki Docker işlemlerini de etkiler.
5. [redis.js](../cmd/rihtim-desktop/frontend/redis.js): `redisQuote`, `redisEntryAction` ve belirsiz sonuç uyarısı.

## Açık konular

- 20 dakikalık bellek ve CPU testi tamamlanmadı. İki deneme Docker dışarıdan durduğu için yarım kaldı, üçüncüsü 13,6. dakikada iptal edildi. WebView2 belleği üçüncüde de arttı, sızıntı olup olmadığı bilinmiyor.
- Çok büyük tekil koleksiyon elemanlarında Lua boyut kontrolünden önce sunucu belleği artabilir.
- RedisInsight ile aynı yük altında maliyet karşılaştırması yapılmadı.
- macOS ve Linux masaüstü ekranı, gerçek uzak sunucu gecikmesi ve paket kaybı denenmedi.
- Docker, WebView2 ve Edge isteyen testler CI'da çalışmaz. Bu yüzden `redis_exec.go`, `redis_pubsub.go` ve `redis_tools.go` CI coverage'ında %0 veya düşük görünür.
- `bin/rihtim-redis.exe` güncel kodla derlendi, elle açılıp denenmedi.

Kanıtlar, bulunan hatalar ve test komutları: [redis-review.md](redis-review.md). Başka sunucu sürümü için `RIHTIM_TEST_REDIS_IMAGE` kullanılır. Ağır testleri aynı anda çalıştırma, 100 bin anahtar testi yük altında 3 dakikalık sınırına takılabilir.
