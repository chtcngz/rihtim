# Redis arayüzü — geliştirme sonu risk ve kanıt listesi

[Plana dön](redis-plan.md)

**22 Aralık 2026 · Windows · Docker Desktop · Redis 7 Alpine**

## Geliştirme sonucu

### Genişletilmiş sürüm

- [Redis 7 entegrasyonu](../internal/explorer/redis_read_e2e_test.go) beş koleksiyon türünde oluşturma, öğe yazma, eski kaydı reddetme ve silmeyi doğruladı. 100.000 anahtarlı küme 1.245 sayfada 47,82 saniyede eksiksiz okundu.
- [Doğrudan bağlantı](../internal/explorer/redis_direct_e2e_test.go) doğru ve yanlış parola, DB yalıtımı, Docker ve TCP üzerinden yayın, abonelik ve aboneliğin kapatılmasını doğruladı.
- [Bağlantı testleri](../internal/explorer/redis_topology_e2e_test.go) Redis TLS sertifika zincirini, güvenilmeyen sertifika reddini, tek birincil düğümlü Cluster ve Sentinel keşfini ve veri işlemlerini doğruladı. İstemci sertifikası aşağıda ayrıca doğrulandı.
- [Uzak Docker kontrolü](../cmd/rihtim-desktop/redis_remote_test.go) TLS test sunucusunda Docker inceleme yanıtını, yanlış motoru ve context değişikliğini sınadı. SSH aşağıda ayrıca doğrulandı.
- [WebView2 senaryosu](../cmd/rihtim-desktop/redis_wails_test.go) Docker bağlantısından sonra doğrudan giriş formu ile aynı değeri yeniden okudu. Hash satırını seçip düzenledi, klasör görünümünü, konsolu, aboneliği, bellek tablosunu, istatistikleri ve yavaş sorguları açtı. Sistem onayının yanıtı testte otomatik verildi.
- Konsol listelenen okuma komutlarını yürütür. Bellek analizi örneklem kullanır. Cluster taraması seçili birincil düğümle sınırlıdır. Başka bir sunucuya otomatik yazma tekrarı yapılmaz.

### Hedef değişimi doğrulaması

- [İki workspace testi](../cmd/rihtim-desktop/redis_target_e2e_test.go) aynı servis, DB 1 ve anahtar adıyla iki canlı Redis kullandı. Onay açıkken workspace değiştirildi, container aynı ad ve portla yeniden oluşturuldu, aynı container yeniden başlatıldı ve doğrudan bağlantının adresi başka sunucuya geçti. Eski istekler tekrar gönderildi. redis-cli ile bağımsız okumada hiçbir hedefte yanlış yazma bulunmadı. Test, workspace geçişinde `App.open` içindeki kilitli bölümü taklit eder. Pencere ve kullanıcı ayarları kullanılmaz.
- [Sentinel ve Cluster testi](../internal/explorer/redis_failover_e2e_test.go) okuma ile yazma arasında gerçek lider değişimi ve iki birincil düğüm arasında slot taşıması yaptı. Güncelleme, silme ve oluşturma eski düğümde reddedildi, yeni düğümün verisi değişmedi.
- **Bulunan ve düzeltilen hata:** Sentinel lideri yazma sırasında değişirse eski liderin kabul ettiği, sonradan silinebilecek yazma başarılı bildiriliyordu. Artık yazmadan sonra lider yeniden sorgulanır. Lider değiştiyse veya Sentinel yanıt vermezse sonuç belirsiz döner. [Birim testi](../internal/explorer/redis_failover_test.go) düzeltmeden önce başarısızdı.
- Ek sorgunun yerel maliyeti p50 2,1 ms, p95 4,2 ms. Düzeltmeli Sentinel yazması toplam p50 4,9 ms, p95 8,8 ms (300 yazma).
- **Kalan sınır:** Sentinel yeni lideri ikinci sorgudan sonra duyurursa veya ağ bölünmüşse kabul edilen yazma yine kaybolabilir. Redis replikasyonu eşzamansız olduğu için istemci bunu tümüyle engelleyemez.

### İstemci sertifikası doğrulaması

- [Gerçek Redis testi](../internal/explorer/redis_mtls_e2e_test.go) istemci sertifikasını zorunlu tutan ve düz metin portu kapalı sunucuyla standalone, tek birincil düğümlü Cluster ve Sentinel modlarını sınadı. Geçerli sertifika ve ara CA zinciriyle keşif, oluşturma, silme, yayın ve abonelik çalıştı.
- Sertifikasız, eksik zincirli, başka CA'dan, süresi dolmuş veya anahtarı uyuşmayan istemci ile güvenilmeyen sunucu reddedildi. [Birim testi](../internal/explorer/redis_mtls_test.go) aynı durumları TLS 1.2 ve 1.3 ile sınar. Reddedilen bağlantıda sunucuya parola dahil hiçbir komut ulaşmadı.
- Kapsam dışı: parola korumalı özel anahtar desteklenmez. Sertifika alanlarının arayüz formundan girilmesi otomatik test edilmedi.

### SSH üzerinden Docker doğrulaması

- [SSH testi](../cmd/rihtim-desktop/redis_ssh_e2e_test.go) yerelde ayrı bir Docker motorunu gerçek OpenSSH sunucusunun arkasında çalıştırır. Okuma, düzenleme, yayın, abonelik ve aboneliğin kapanması, onay sırasında context değişimi, tünelin kopması ve sunucunun donması sınandı. Yerel motorda aynı adlı Redis değişmedi. Gerçek ağ gecikmesi ve paket kaybı sınanmadı.
- **Düzeltilen hata, sunucu anahtarı:** known_hosts içinde yalnızca ed25519 veya yalnızca RSA kaydı varken doğru sunucu "key mismatch" ile reddediliyordu. Artık kayıtlı anahtar türü istenir. Bilinmeyen ve değişmiş anahtarlar yine reddedilir.
- **Düzeltilen hata, donan bağlantı:** El sıkışma, soket açma ve okurken kapatma, yanıt vermeyen sunucuda süresiz bekleyebiliyordu. Artık çağıranın süresine uyar. Yanıt vermeyen ortak SSH bağlantısı 3 saniyelik kontrolden sonra bırakılır, çalışan bağlantıdaki diğer akışlar kesilmez. [Birim testleri](../internal/docker/ssh_test.go) düzeltmeden önce başarısızdı.
- Yerel akış hızı üç tekrarın medyanında önce 412, sonra 431 MiB/sn. Tekrarlar 265–631 arasında oynadı, belirgin fark görülmedi.
- **Sınır:** Sınanan OpenSSH 10 sunucusu `AllowTcpForwarding no` ayarında Docker soketine yönlendirmeyi de reddetti. Böyle sunucularda uzak context çalışmaz.

### Önceki sürüm ve ortak kontroller

İşaretlenmeyen satırlarda en az bir doğrulama açık. Yerel geliştirme için ek araç olarak kullanıma hazır. RedisInsight ve datacc erişimi korundu.

| Kontrol | Kanıt |
| --- | --- |
| A1, A2, A10, B1 | [Go oturum testleri](../cmd/rihtim-desktop/redis_test.go) eski workspace, DB, geçersiz yetki, çift gönderim ve onay sırasında oturum kapanmasını sınar. Hedef tam container kimliğine bağlıdır. İki canlı workspace ve yeniden oluşturma yukarıdaki testte doğrulandı. |
| A3–A8 | [Redis testi](../internal/explorer/redis_read_e2e_test.go) şifreli Redis'te iki DB, geçersiz DB, boş ve ikili veri, beş tür, eksik anahtar, 100.000 baytlık String ve büyük List elemanını sınadı. Sabit veri kümesindeki 100.000 anahtarın tamamı 1.245 sayfada bulundu. İki çalıştırmada 40,33 ve 61,70 saniye ölçüldü. İkincisinde başka testler de çalışıyordu. |
| A3, A5, B6 | [Edge senaryosu](../cmd/rihtim-desktop/tests/redis-smoke.html) sahte Wails yanıtlarıyla geç DB yanıtı, boş ara sayfa, 64 bit cursor, tekrar, HTML, iptal ve çift tıklamayı sınadı. [JS testleri](../cmd/rihtim-desktop/tests/redis.test.cjs) büyük sayı, yinelenen JSON alanı ve ikili gösterimi doğruladı. |
| B2–B8 | Gerçek Redis testinde rakip değer, süre ve tip değişikliği korundu. İki eşzamanlı oluşturma isteğinden biri kazandı. Bitiş zamanı korundu, süresi geçen anahtar geri oluşmadı. Yazma izni kaldırıldığında veri değişmedi. Redis yazdıktan sonra yanıtın son baytı kesildiğinde sonuç belirsiz döndü. [Birim testleri](../internal/explorer/redis_change_test.go) geçersiz süre, eksik önizleme ve beklenmeyen yanıtı sınar. |
| B3, B7 | [Wails testi](../cmd/rihtim-desktop/redis_wails_test.go) geçici workspace ve gerçek Redis ile gizli WebView2 penceresinde oluşturma, güncelleme, süre atama, süre kaldırma ve silmeyi tamamladı. İşletim sistemi onay yanıtı otomatik verildi. Son değer ve silme bağımsız redis-cli okumasıyla doğrulandı. |

## Veri doğruluğu kontrolü (22.12.2026)

[Doğruluk testi](../internal/explorer/redis_fidelity_e2e_test.go) ekranın kullandığı okuma ve yazma yollarını bağımsız bir istemciyle karşılaştırır. Docker ve doğrudan bağlantı ayrı ayrı sınanır.

- 300 rastgele kayıtla (ikili veri, boş değer, satır sonu, geçersiz UTF-8) anahtar, hash, list, set, zset ve stream bayt bayt aynı okundu.
- 15 zor metin düzenlenip kaydedildi. Değer aynı kaldı, anahtarın süresi ve hash'in diğer alanları değişmedi.
- 8 eşzamanlı istemcinin 368 onaylanan yazmasının tamamı korundu. Çakışan yaklaşık 1.000 yazma reddedildi.

Bulunan ve düzeltilen hatalar:

- "Öğe yaz" ile girilen ad zaten varsa eski hash veya zset değeri uyarısız değişiyordu. Artık reddedilir, değiştirme yalnızca öğenin kendi satırından yapılır.
- Kendi süresi olan bir hash alanını düzenlemek (Redis 7.4+) süreyi siliyor, geçici veriyi kalıcı yapıyordu. Süre artık korunur. Süreyi okuma veya yazma yetkisi yoksa hiçbir şey yazılmaz.
- Yalnızca görünmez karakterle ayrılan anahtarlar aynı görünüyordu. Artık karakterin kodu gösterilir. Değerlerde kenar boşlukları ve görünmez karakterler ayrıca belirtilir.
- "Yazma sonucu belirsiz" uyarısı yenileme başarısız olsa da kayboluyordu. Artık başarılı okumaya kadar kalır.
- Hazır olmayan Cluster'ın kesin reddi "belirsiz" gösteriliyordu. Artık hiçbir şeyin değişmediği söylenir.
- Valkey 8 ve 9'da Docker üzerinden her yazma "Redis değişti" diye reddediliyordu, doğrudan bağlantı da Cluster düğümünü tanımıyordu. Neden, `redis_mode` alanının adının `server_mode` olmasıydı.
- Sistem onay penceresi birleşik aksanları (ş ile s + işaret) ve boş görünen harfleri ayırt etmiyordu. Artık Redis ekranı gibi kodlarını gösterir.

| Sunucu | Doğruluk ve yazma | Cluster ve Sentinel | İstemci sertifikası | 100.000 anahtar |
| --- | --- | --- | --- | --- |
| Redis 7.0.15, 7.2.17 | Geçti | Geçti | Denenmedi | Denenmedi |
| Redis 7.4.12 | Geçti | Geçti | Geçti | Geçti |
| Redis 8.12.2 | Geçti | Geçti | Geçti | Geçti |
| Valkey 7.2 | Geçti | Geçti | Denenmedi | Denenmedi |
| Valkey 8.1.13 | Geçti | Geçti | Geçti | Denenmedi |
| Valkey 9.2.2 | Geçti | Geçti | Geçti | Geçti |
| Redis 6.2.24 | Desteklenmiyor: `EVAL_RO` yok, okuma "Redis 7" uyarısıyla reddedilir | — | — | — |

Alan süresi testleri yalnızca bu özelliği olan sunucularda (Redis 7.4, 8 ve Valkey 9) çalışır. Başka bir sürümü denemek için `RIHTIM_TEST_REDIS_IMAGE=valkey/valkey:8-alpine` ortam değişkeni verilir.
Hash yazmasına eklenen süre kontrolünün medyan maliyeti yaklaşık 0,01 ms'dir (üç tekrar, 100.000 istek).

## Açık konular

- A8 — Go tarafı Docker yanıtını 320 KiB ile sınırlar. Lua, büyük koleksiyon elemanını boyut kontrolünden önce Redis belleğine alabilir. Sunucu tepe belleği ölçülmedi.
- A9 — Anahtar, kalıp ve değerler [Docker Exec standart girdisine](../internal/explorer/redis_exec.go) taşındı. Parola REDISCLI_AUTH üzerinden verilir. Redis tanılama araçları ve ayrıcalıklı Docker erişimi hassas veriler görebilir.
- B2 — Değer, tür ve bitiş zamanı değişip tamamen eski haline dönerse ara geçmiş belirlenemez. Belirsiz sonuçta otomatik tekrar yapılmaz.
- C1–C4 — Başka işletim sistemleri, aktif RedisInsight ile eş yük ve uzun süreli bellek davranışı açık. 20 dakikalık test iki kez denendi, ikisinde de Docker dışarıdan durdurulduğu için tamamlanamadı.

## A — Yanlış veri gösterme ve yanlış hedef riski

| Durum | Risk | Doğrulama ve beklenen sonuç |
| --- | --- | --- |
| [ ] A1 | Workspace veya DB karışması | İki projede aynı servis ve anahtar adını kullan. DB 0 ve 1 arasında hızlı geçiş yap. Eski yanıtı geciktir. Yeni görünümde önceki hedefe ait tek bir satır bile görünmemeli. |
| [ ] A2 | Port başka sunucuya geçti | Container'ı aynı ad ve portla yeniden oluştur. Uzak Docker context ile aynı yerel portu da dene. Eski oturum geçersiz olmalı. Yanlış sunucuya parola veya komut gönderilmemeli. |
| [x] A3 | Anahtar atlama veya yanlış toplam | Sabit 100 bin anahtarın tam tarama sonucunu bağımsız örnek veriyle küme olarak karşılaştır. Boş ara sayfa, tekrar ve büyük cursor simüle et. Canlı ekleme ve silmede kesin toplam iddiası olmamalı. |
| [ ] A4 | Bayt kaybı | Boş anahtar, NUL, geçersiz UTF-8, farklı Unicode normalizasyonları, satır sonları ve ikili değerleri karşılaştır. Ham sonuçlar bayt bayt aynı kalmalı. Aynı görünen anahtarlar ayrı seçilebilmeli. |
| [x] A5 | Sayı veya JSON bozulması | 2⁵³ üzerindeki tam sayıları, yinelenen JSON alanlarını ve sondaki boşlukları dene. Biçimlendirme özgün veriyi etkilememeli. İçerik HTML veya betik olarak çalışmamalı. |
| [ ] A6 | Tür ve süre tutarsızlığı | Okuma sırasında türü değiştir, anahtarı sil veya süresini doldur. Boş String, bulunamadı, erişim reddi ve geçici hatalar ayrılmalı. PTTL -1 süresiz, -2 yok, 0 ise kalan süre sıfır ms olarak ele alınmalı. |
| [ ] A7 | Koleksiyonun yanlış gösterimi | List sırası ve tekrarları, Hash alan/değer eşleşmesi, Set üyeliği ve eşit skorlu ZSet sırasını bağımsız istemciyle karşılaştır. Sayfa sınırlarında sabit veriden kayıt kaybolmamalı. |
| [ ] A8 | Büyük yanıt ve bellek taşması | Büyük String, tek dev Hash alanı ve uzun anahtar dene. SCAN COUNT kesin üst sınır sağlamaz. İstemcinin yanıtı belleğe almadan önceki sınırını da test et. Güvenli okunamayan görünümü kapat. |
| [ ] A9 | Gizli bilgi sızıntısı | Sahte parola ve hassas değer ile hata üret. Log, audit, hata mesajı, kalıcı ayarlar ve frontend olaylarını incele. Parola veya ham değerler tanılama kayıtlarına düşmemeli. TLS doğrulama hatasında bağlantı durmalı. |
| [ ] A10 | Salt okunur modun aşılması | UI dışından Wails metodunu çağırmayı dene. Go katmanı yazmayı reddetmeli. Test Redis'inde komut kaydını incele. Veri değiştiren komut çalışmamalı. |

## B — Veri kaybı ve düzenleme riskleri

Her denemede ikinci, bağımsız bir Redis istemcisiyle hedefin ve aynı isimli diğer DB anahtarının önceki ve sonraki ham değerini, türünü ve mutlak son kullanma zamanını karşılaştır.

| Durum | Risk | Doğrulama ve beklenen sonuç |
| --- | --- | --- |
| [x] B1 | Eski editör yanlış hedefe yazar | Editör açıkken workspace, DB, context veya container değiştir. Eski isteği yeniden gönder. Her iki hedef de değişmeden kalmalı. |
| [x] B2 | Başkasının değişikliği ezilir | İkinci istemciyle okuma sonrası değeri, yalnızca süreyi veya türü değiştir. Karşılaştırma ve yazma aynı Lua betiğinde atomik yürümeli. Çakışma gösterilmeli. İkinci istemcinin sonucu korunmalı. |
| [x] B3 | Süre uzar veya anahtar geri gelir | Süreli anahtarı bekletip düzenle. Mutlak bitiş zamanı aynı kalmalı. Süresi geçen anahtar güncellemeyle geri oluşmamalı. Süresiz anahtar süresiz kalmalı. |
| [x] B4 | Oluşturma yarışında veri ezilir | İki istemciden aynı anahtarı eşzamanlı oluştur. Yalnızca bir işlem başarılı olmalı. Diğeri çakışma göstermeli. |
| [x] B5 | Kısmi kayıt | Önizlemesi kırpılmış, ikili veya desteklenmeyen türde kayıt isteği gönder. Backend reddetmeli. Düzenleme desteklenen metinde değişmeden kaydetme bayt kaybına yol açmamalı. |
| [x] B6 | Belirsiz sonuç ve çift yazma | Sunucu komutu aldıktan sonra yanıtı kes. Çift tıkla ve bağlantıyı yenile. İstemci kütüphanesi dahil otomatik tekrar olmamalı. Başarı bildirimi verilmemeli. |
| [x] B7 | Yanlış silme veya süre | Benzer isimli iki anahtarla tekil silme, iptal ve TTL kaldırmayı dene. Doğru hedef onayda görünmeli. Sıfır, negatif, taşan ve birimi belirsiz süreler reddedilmeli. |
| [ ] B8 | Eksik sunucu veya ACL desteği | Koşullu yazma komutunu engelle, salt okunur replika ve desteklenmeyen sürüm dene. Koşulsuz yazmaya geçilmemeli. Betik içindeki komut hatası da başarısızlık sayılmalı. |

## C — İşletim ve uyumluluk

- [ ] C1 — RedisInsight kurulu ve kurulu olmayan durumları dene. Elle eklenen bağlantılar ve datacc PostgreSQL + Redis görünümü korunmalı.
- [ ] C2 — Ekranı 50 kez açıp kapat. Bağlantı, goroutine, zamanlayıcı, varsa tünel ve yardımcı container sayısı sürekli artmamalı. Uygulama beklenmedik şekilde kapanınca kalan kaynakları denetle.
- [ ] C3 — Windows, macOS ve Linux için test edilen Docker bağlantı türlerini, Redis sürümlerini ve desteklenmeyen kombinasyonları kaydet. Redis uyumlu image keşfi tek başına uyumluluk kanıtı sayılmasın.
- [ ] C4 — Ölçüm tablosunu doldur. Yeni arayüz ve eski eklentinin birlikte açık kalmasının maliyetini de raporla.

## Performans

Genişletilmiş sürümde tek WebView2 denemesinde başlangıçta 312,1 MiB, koleksiyon ve analiz ekranları kullanıldıktan sonra 360,1 MiB, 50 kez yeniden açılıp kapandıktan sonra 371,4 MiB ölçüldü. 50 taramanın p50 değeri 40,1 ms ve p95 değeri 52,5 ms oldu. CPU süresi taramalar boyunca 0,188 saniye arttı. Süreç sayısı 7, ilk açılıştan sonraki goroutine sayısı 10 olarak kaldı. Tek ölçüm bellek sızıntısını dışlamaz.

### Uzun süreli bellek ve CPU testi (yarım kaldı)

[Dayanıklılık testi](../cmd/rihtim-desktop/redis_soak_test.go) 22 Aralık 2026'da 20 dakika için başlatıldı, **11,6. dakikada kırıldı ve tamamlanmadı**. Docker Desktop günlüğüne göre 18:11:17'de `DockerCli.exe -Shutdown` çalıştırıldı. Test hemen ardından abonelik mesajı beklerken zaman aşımına uğradı. Kapanış ve boşta bekleme ölçümleri alınamadı.

O ana kadar 561 döngü tamamlandı. Her döngü pencereyi açtı, dört anahtar okudu, bir analiz aracı ve bir abonelik kullandı, sonra kapattı. Docker ve doğrudan bağlantı sırayla kullanıldı. Örnekler dakikada bir, pencere kapalıyken alındı. İlk iki yük örneği ısınma sayıldı.

| Ölçüm | 3,7. dk | 11,6. dk | Eğilim |
| --- | --- | --- | --- |
| Go heap (GC sonrası) | 1,5 MiB | 1,5 MiB | +0,5 MiB/saat |
| Go özel bellek | 60,2 MiB | 61,5 MiB | +9,3 MiB/saat |
| WebView2 özel bellek | 243,7 MiB | 254,9 MiB | +71 MiB/saat |
| JS heap | 4,3 MiB | 4,7 MiB | +4,2 MiB/saat |
| Goroutine | 10 | 10 | sabit |
| Handle | 430 | 440 | 430–444 arasında |
| İş parçacığı | 22 | 24 | 22–25 arasında |
| Süreç | 7 | 7 | sabit |
| Redis bağlantısı | 2 | 2 | sabit, ikisi de testin kendisi |
| Container'da kalan abonelik | 0 | 0 | sabit |

- Yük altında CPU ortalaması tek çekirdeğin %9,6'sı oldu. Docker ve Redis dahil değildir.
- Bağlantı, abonelik, goroutine veya süreç birikimi görülmedi.
- **WebView2 belleği açık konu.** Sekiz dakikada 11 MiB arttı, örnekler 244–255 MiB arasında dalgalandı. Bu kadar kısa sürede saatlik eğilim güvenilir değildir. Sızıntı veya önbellek dolması ayırt edilemedi. JS çöp toplaması test tarafından tetiklenemedi.

**İkinci deneme de geçersiz.** 83. döngüde, 2. dakika dolaylarında kırıldı. Docker günlüğüne göre o sırada Docker'ın disk klasörü ayarı değiştirildi ve motor 18:15:37'de yeniden başlatıldı. Tek yük örneği alındığı için bu denemeden sonuç çıkarılmadı. Test, Docker'ın kesintisiz açık kaldığı 25 dakikada tekrarlanmalı.

**Üçüncü deneme kullanıcı isteğiyle iptal edildi.** 13,6. dakikaya kadar 812 döngü hatasız tamamlandı. Kapanış ve boşta bekleme ölçümleri alınmadı, bu yüzden geçmiş sayılmaz. İlk iki yük örneği yine ısınma sayıldı.

| Ölçüm | 3,6. dk | 13,6. dk | Eğilim |
| --- | --- | --- | --- |
| Go heap (GC sonrası) | 1,5 MiB | 1,6 MiB | +0,6 MiB/saat |
| Go özel bellek | 60,6 MiB | 61,9 MiB | +7,9 MiB/saat |
| WebView2 özel bellek | 256,1 MiB | 272,3 MiB | +101 MiB/saat |
| JS heap | 5,0 MiB | 5,3 MiB | +1,6 MiB/saat |
| Goroutine | 10 | 10 | sabit |
| Handle | 440 | 450 | 440–454 arasında |
| Redis bağlantısı | 2 | 2 | sabit, ikisi de testin kendisi |
| Container'da kalan abonelik | 0 | 0 | sabit |

- Yük altında CPU ortalaması tek çekirdeğin %10,0'u oldu.
- **WebView2 belleği bu denemede de arttı** ve on dakikada durulmadı (256,1–272,3 MiB). JS heap neredeyse sabit kaldığı için artış büyük ölçüde onun dışında. Sızıntı mı önbellek mi olduğu ayırt edilemedi.
- Test dakikada yaklaşık 60 açma ve kapama yapar. Normal kullanımdaki artış hızı ölçülmedi.

### İlk sürümün karşılaştırma ölçümleri

RedisInsight 3.12.0 ağsız container içinde arayüz açılmadan çalıştırıldı. Yaklaşık beş dakikada alınan 15 docker stats örneğinde bellek medyanı 118,6 MiB, tepe değeri 127,1 MiB, CPU medyanı %0,00 ve tepe değeri %0,69 oldu.

Wails ölçümü gizli test penceresinin Go ve WebView2 süreçlerindeki çalışma kümelerinin toplamıdır. Docker ve Redis dahil değildir. Paylaşılan sayfalar birden çok kez sayılabilir. Üç tekrarda bir anahtarlı DB üzerinde 50 tarama ve 50 yeniden açma yapıldı.

| Tekrar | Başlangıç MiB | Açık MiB | Açılış farkı MiB | 50 açma sonrası kapalı MiB | Tarama p50 / p95 ms | 50 tarama CPU süresi |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | 351,1 | 381,3 | 30,2 | 395,4 | 35,9 / 39,4 | 0,094 sn |
| 2 | 356,8 | 384,8 | 28,0 | 398,2 | 35,8 / 38,6 | 0,203 sn |
| 3 | 353,9 | 381,8 | 27,9 | 395,3 | 36,1 / 44,6 | 0,187 sn |

Her tekrarda süreç sayısı 7, ilk açılış sonrasında goroutine sayısı 10 olarak kaldı. Kapatmadan 1,5 saniye sonra toplam çalışma kümesi başlangıcın 41,4–44,3 MiB üzerindeydi. Uzun süreli bellek profili alınmadan bu artışın kalıcı olup olmadığı bilinmiyor. Tarama süreleri Wails çağrısını içerir. Ekran çizimi dahil değildir.

Docker ve Windows çalışma kümesi verileri farklı yöntemlerle alındı. Bunlardan net RAM veya CPU tasarruf yüzdesi hesaplanamaz. Tam karşılaştırma için aynı iş yüküyle aktif RedisInsight, tarayıcı, Redis sunucusu ve Docker maliyetleri birlikte ölçülmeli.

## Testleri tekrarlama

```powershell
go test -tags e2e ./internal/explorer -run TestRedis -count=1 -v
go test -tags e2e ./cmd/rihtim-desktop -run 'TestRedis(Target|SSH)' -count=1 -v
$env:RIHTIM_REDIS_PERF="1"
go test -tags production,redisui ./cmd/rihtim-desktop -run TestRedisWindow -count=1 -timeout 100s -v
$env:RIHTIM_REDIS_SOAK="20m"; $env:RIHTIM_REDIS_SOAK_CSV="$env:TEMP\redis-soak.csv"
go test -tags production,redisui ./cmd/rihtim-desktop -run TestRedisSoak -count=1 -timeout 35m -v
```

Testler yerel redis:7-alpine imajı gerektirir. İkinci komut Windows WebView2 kullanır.

## Karar

RedisInsight varsayılanlarını değiştirme ve otomatik kaldırma ertelendi. Mevcut araçlara dönmek için pencereyi kapatıp datacc veya RedisInsight'ı açmak yeterli. Araç değiştirmek Redis'e uygulanmış düzenlemeleri geri almaz.
