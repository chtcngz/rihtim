# Rıhtım: Claude için çalışma kuralları

Bu dosya, bu repoda çalışan her Claude oturumunun (ve insan katkıcıların) uyduğu kuralları anlatır.
Genel kurulum ve derleme için [CONTRIBUTING.md](CONTRIBUTING.md).

## Testler (zorunlu)

1. **Her yeni geliştirme ve her düzeltme, birim ya da entegrasyon testiyle birlikte gelir.** Davranışı
   değişen ya da eklenen her kod için o davranışı doğrulayan bir test yazılır. Hata düzeltmesinde önce
   hatayı yakalayan (düzeltmeden önce kırmızı olan) test yazılır, sonra düzeltme yapılır.
2. **Performansı etkileyen değişikliklerde yük testi de çalıştırılır** (`scripts/perf-*`). Sıcak yollar,
   döngüler, I/O, eşzamanlılık, önbellek, Docker/compose çağrıları ve başlangıç süresine dokunan her
   değişiklik bu kapsamdadır. Sonuçlar (öncesi/sonrası) PR açıklamasına yazılır.
3. Test eklemeden PR açılmaz. Gerçekten test gerektirmeyen değişiklikler (yalnızca yorum, yeniden
   adlandırma, davranışı değiştirmeyen refactor) için PR'a `no-tests-needed` etiketi eklenir ve nedeni
   açıklamada yazılır.
4. Bir test atlanmaz, devre dışı bırakılmaz, gevşetilmez ya da `t.Skip` ile susturulmaz; yalnızca ortamda
   gerçekten olmayan bir şey için (Docker yok, Windows'a özgü) koşullu atlama yapılır.

### CI kapısı

`.github/workflows/test-gate.yml` her PR'da GitHub'ın runner'larında (`ubuntu-latest`) çalışır ve şu
durumlarda PR'ı kırmızı yapar:

- bir Go dosyası `gofmt` ile biçimlenmemişse,
- `go vet` ya da herhangi bir Go testi (`internal`, `cmd/rihtim`, `cmd/rihtim-desktop`, `tools`) ya da
  frontend testi kırılırsa,
- Go kodu değişip hiçbir `*_test.go` (ya da `testdata/`) değişmemişse; frontend kodu
  (`cmd/rihtim-desktop/frontend/*.js`) değişip hiçbir `cmd/rihtim-desktop/tests/*.test.cjs`
  değişmemişse (`no-tests-needed` etiketi bu kontrolü atlar),
- toplam Go coverage'ı base dalınkinden 0.1 puandan fazla düşerse.

Kontrollerin kendisi `tools/testgate` içindedir; yerelde de çalıştırılabilir:

```bash
go run ./tools/testgate changes -base origin/main -head HEAD
go test -covermode=set -coverprofile=/tmp/head.out ./internal/... ./cmd/rihtim ./cmd/rihtim-desktop
go run ./tools/testgate coverage -base /tmp/base.out -head /tmp/head.out
```

## Test komutları

```bash
# PR'dan önce hepsi yeşil olmalı
gofmt -l .   # hiçbir şey yazmamalı
go vet ./internal/... ./cmd/relay ./cmd/rihtim ./cmd/rihtim-desktop ./tools/...
go test ./internal/... ./cmd/relay ./cmd/rihtim ./cmd/rihtim-desktop ./tools/...
node --test 'cmd/rihtim-desktop/tests/*.test.cjs'

# Tek paket / tek test
go test ./internal/stack -run TestInstallFresh -v
node --test cmd/rihtim-desktop/tests/logs.test.cjs

# Coverage
go test -coverprofile=/tmp/c.out ./internal/stack && go tool cover -func=/tmp/c.out | tail -1

# Windows'a özgü terminal kodu (ConPTY) Windows'ta da test edilir
go test ./internal/hostterm
# Pencerenin WebView2 katmanı (kendi düzeltmelerimizle, third_party/go-webview2): yalnızca Windows'ta
go test github.com/wailsapp/go-webview2/pkg/edge

# Yük testi (performansa dokunan değişikliklerde)
ls scripts/perf-*   # her betiğin başındaki açıklamaya göre çalıştırılır
```

Entegrasyon testlerinin bir kısmı Docker ve Docker Compose ≥ 2.27 ister (üretilen compose dosyalarını
`docker compose` doğrular, `*e2e*_test.go` gerçek konteyner açar). Docker yoksa bu testler kendini atlar.

## Klasör yapısı ve testlerin yeri

| Yer | Ne | Testi |
| --- | --- | --- |
| `internal/<paket>/` | Uygulama mantığı (stack, config, generate, importer, plugins, explorer, docker…) | Aynı klasörde `<dosya>_test.go`, aynı paket (`package stack`). Girdi dosyaları `testdata/` altına. |
| `internal/<paket>/*e2e*_test.go` | Gerçek Docker ile uçtan uca entegrasyon | Docker yoksa `t.Skip("no Docker engine")`; konteynerler `t.Cleanup` ile silinir. |
| `cmd/rihtim/` | CLI | `cmd/rihtim/*_test.go` |
| `cmd/relay/` | Kaos testi sürerken (`internal/lab`) ve Arayüz sekmesi tarayıcı hatalarını toplarken (`internal/pageprobe`, `internal/browser`) servisin önünde duran küçük aktarıcı. Değişince `go run ./tools/relayimage` çalıştırılır, imaj masaüstü uygulamasının içine girer. Kafka ve NATS ekranları datacc reposundadır | `cmd/relay/main_test.go`, `internal/explorer/relay_test.go`, `cmd/rihtim-desktop/frontend_test.go` |
| `internal/ownengine/` | Docker'ı olmayan Windows'ta Rıhtım'ın kendi motoru: kurulum, motoru ayakta tutan yardımcı (masaüstü programının `--engine-helper` hali), WSL'deki temsilci (`agent/`, `cmd/engine-agent`). Temsilci değişince `go run ./tools/engineagent` çalıştırılır. İnternetsiz kurulumun dosyasını `go run ./tools/enginepackage <klasör>` hazırlar (Docker ister), sürümle birlikte yayınlanır | Aynı klasörde `_test.go`; uçtan uca `e2e_windows_test.go` yalnız GitHub'ın Windows'unda (`RIHTIM_TEST_OWN_ENGINE=1`) |
| `internal/enginecopy/` | Bir Docker motorundan öbürüne imaj ve birim (volume) kopyalama: Docker Desktop'tan Rıhtım'ın motoruna geçiş. Ekranı `cmd/rihtim-desktop/enginecopy.go` ve `frontend/enginecopy.js` | Aynı klasörde `_test.go` (`copy_e2e_test.go` iki gerçek motorla); Docker Desktop'ın yanında `scripts/ui-test/scenarios/beside.mjs`, yalnız GitHub'ın Windows'unda |
| `internal/askai/` | "AI'a sor": bilgisayardaki Claude CLI'a hata sorma. Ekranı `cmd/rihtim-desktop/ai.go`, `frontend/errors.js` (hangi satırlar bir hata, AI'a ne gider), `frontend/errtab.js` (Hatalar sekmesi, neden kutusu), `frontend/ai.js` (panel), `frontend/aiset.js` (App Settings › AI: CLI'ın `settings.json` dosyası; anahtar örtülü gelir, `internal/askai/settings.go`). Giden metin "Gönderileni gör" ile birebir aynı kalmalı | Aynı klasörde `_test.go`, `cmd/rihtim-desktop/ai_test.go`, `tests/errors.test.cjs`, `tests/ai.test.cjs`, `tests/aiset.test.cjs`; gerçek CLI ve sunucu testlerde yoktur |
| `internal/explorer/dataccimage/` | datacc'nin masaüstü uygulamasının içine giren imajı. `go run ./tools/dataccimage` en yeni sürümü indirir (commit edilmez) | `tools/dataccimage/main_test.go`, `internal/explorer/datacc_versions_test.go` |
| `internal/applog/`, `internal/anon/`, `internal/report/` | Rıhtım'ın kendi günlüğü (`applog.For("bölüm")`), ona giren her şeyin anonimleştirilmesi ve sorun raporu. Yeni kod hatayı `applog` ile yazar; ad, adres ya da parola taşıyan değer kendi anahtarıyla verilir (`"service", ad`) | Aynı klasörde `_test.go` |
| `cmd/rihtim-desktop/*.go` | Masaüstü uygulamasının Go tarafı (Wails) | `cmd/rihtim-desktop/*_test.go` |
| `cmd/rihtim-desktop/frontend/*.js` | Masaüstü arayüzü (düz JS, paket yöneticisi yok) | `cmd/rihtim-desktop/tests/<ad>.test.cjs`, `node:test` ile |
| `tools/` | Geliştirme/CI araçları (`testgate`) | Aynı klasörde `_test.go` |
| `scripts/perf-*` | Yük/performans testleri | — |

## Örnek test kalıpları

**Tablo güdümlü birim testi (Go)**, repodaki genel kalıp:

```go
func TestClassify(t *testing.T) {
	cases := map[string]Kind{
		"internal/stack/stack.go":      GoCode,
		"internal/stack/stack_test.go": GoTest,
	}
	for in, want := range cases {
		if got := Classify(in); got != want {
			t.Errorf("Classify(%q) = %v, want %v", in, got, want)
		}
	}
}
```

**Dosya sistemiyle çalışan test**: geçici klasör `t.TempDir()`, girdi dosyaları `testdata/`:

```go
func TestCopyable(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.yml")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// ...
}
```

**Docker gerektiren entegrasyon testi**: ortam yoksa atla, kendi kaynaklarını temizle:

```go
func TestE2EExplorers(t *testing.T) {
	if docker.DefaultManager().ActiveClient() == nil {
		t.Skip("no Docker engine")
	}
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", "xp-pg").Run() })
	// ...
}
```

**Frontend testi**: `app.js` gibi dosyalardan test edilecek fonksiyonu `vm` ile tek başına çalıştır
(bkz. `cmd/rihtim-desktop/tests/logs.test.cjs`):

```js
// Run with node --test cmd/rihtim-desktop/tests/logs.test.cjs
const test = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const vm = require("node:vm");

const app = readFileSync(require.resolve("../frontend/app.js"), "utf8");
const context = vm.createContext({});
vm.runInContext(app.slice(app.indexOf("const LOG_TIME"), /* ... */) + "\nthis.parseLines = parseLines;", context);

test("JSON lines are records of their own", () => {
  assert.deepEqual(/* ... */);
});
```

## Metinler

Arayüzdeki her metin Türkçe ve İngilizcedir: `__("English {0}", x)` yazılır, Türkçesi `frontend/i18n-tr.js`'e (Go'da `internal/i18n`)
eklenir. Ayrıntısı [CONTRIBUTING.md](CONTRIBUTING.md).

## Skill'ler

Sık yapılan işlerin adımları ve tuzakları `.claude/skills/` altındadır: `pull-request` (kontrol, PR, birleştirme), `screenshots`
(ekranın resmi), `ui-test` (gerçek pencerenin Windows ve macOS testleri), `release` (sürüm çıkarma), `problem-report` (sorun
raporundan nedeni bulma), `gemini-design` (ekranı Gemini ile tasarlama). `pull-request`, `screenshots` ve `gemini-design`
datacc'de de vardır, ikisi birlikte değişir. Bir adım değişince ya da yeni bir tuzak çıkınca ilgili
dosya aynı PR'da güncellenir. Depo herkese açıktır: kişisel bilgi, bilgisayar adı ya da şirket adı yazılmaz.

## Commit ve PR

- Başlıklar [Conventional Commits](https://www.conventionalcommits.org/) biçiminde (`feat(desktop): …`,
  `fix(cli): …`). `main`'e her birleşme bir sürüm çıkarır (`build.yml`): `feat` minor, diğerleri patch.
- PR açıklamasında "Testing" bölümüne hangi testlerin eklendiği ve (gerekiyorsa) yük testi sonuçları yazılır.
