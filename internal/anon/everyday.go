package anon

import (
	"regexp"
	"strings"
	"unicode"
)

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// everyday are the words that tell nothing about whose something is.
var everyday = set(`
a an and any all as at be by do for from has have if in into is it its no not of off on or out the this to up with without yes true false null none
rihtim rıhtım datacc docker compose dockerd containerd moby buildx buildkit desktop engine wsl wslg windows linux ubuntu debian alpine alma centos macos darwin amd64 arm64
api app apps application web www site ui frontend backend front back server client service services gateway proxy router route routes auth login user users admin root system
worker workers job jobs scheduler cron queue broker message messages event events stream streams topic topics consumer producer listener batch task tasks
db database databases data postgres postgresql pg pgadmin pgbouncer pgdata mysql mariadb mongo mongodb redis redisinsight valkey sqlite oracle mssql sqlserver elasticsearch opensearch kibana
logstash filebeat fluentd fluentbit clickhouse cassandra scylla neo4j influxdb timescale timescaledb cockroach minio s3 mc bucket
kafka zookeeper kraft redpanda akhq ui rabbitmq nats jetstream activemq artemis pulsar mosquitto schema registry connect debezium
traefik nginx apache httpd caddy haproxy envoy keycloak vault consul etcd ldap openldap dex
grafana prometheus loki tempo jaeger zipkin otel collector exporter alertmanager node cadvisor sentry sonarqube sonar nexus harbor jenkins gitlab github gitea runner runners
mail mailhog mailpit smtp imap wiremock mock mocks mockserver localstack selenium swagger openapi whoami hello world demo sample samples example examples test tests testing e2e
java jdk jre spring boot maven gradle mvn tomcat jetty python django flask fastapi celery php laravel composer ruby rails go golang rust cargo dotnet aspnet csharp
npm yarn pnpm vite webpack angular react vue next nuxt express js ts typescript javascript html css json yaml yml xml toml ini properties sql sh bash zsh cmd ps1 powershell exe dll
main master develop development dev prod production stage staging local localhost remote default latest stable edge release debug info warn warning error trace fatal log logs
config configs configuration settings setting env envs environment secret secrets cert certs certificate key keys token password file files folder dir path home host hosts port ports
network networks volume volumes image images container containers build builds context dockerfile target tag tags platform profile profiles restart always unless stopped failure on
depends condition started healthy unhealthy health healthcheck interval timeout retries start stop period command entrypoint expose environment labels label driver options external
name names type bind source read only ro rw rprivate size limit limits memory cpus cpu replicas deploy resources reservations mode replicated global ingress bridge
version versions project projects workspace workspaces src source sources lib libs bin obj out dist target etc usr var opt tmp temp run mnt srv work root home cache caches
users documents belgeler downloads indirilenler desktop masaüstü masaustu ideaprojects appdata roaming program programs x86 windows system32 onedrive repos repo git code
index init setup install installer update upgrade migrate migration migrations seed backup backups restore snapshot snapshots archive export import bundle generated override
overlay nginx.conf rihtim.yaml rihtim.exe docker-compose compose.yaml gitignore editorconfig readme license pom package lock tsconfig vite.config
create delete remove rm ps ls inspect pull push exec attach wait kill pause unpause rename stats top logs events prune system info ping version df filter format all quiet
json table state status exited running created dead removing paused id ids label no-trunc tail follow since until timestamps f d p q a t e v i u w c n
helper studio tool tools plugin plugins extension extensions explorer relay reach chaos lab switch stand standin ide intellij vscode idea
net core common shared model models util utils service controller handler exception runtime io http https tcp udp tls ssl ssh ftp ws grpc rest graphql
primary replica secondary read write sentinel cluster node1 node2 node3 one two three first second third new old
tr com org gov edu lookup entrypoint initdb pgdata mysqld conf proc cgroup dev null share cacerts ssl letsencrypt certbot nodes v pipe rihtim_engine docker_engine docker_engine_control sock
ethernet wi-fi wifi wireless adapter vethernet loopback bluetooth lan vpn tunnel tap tun virtual interface local area connection bağlantı ağ yerel
report seconds get post put printf csv save appendonly maxmemory policy allkeys lru lfu noeviction cli isready ready live liveness readiness probe shell completed successfully scripts script internal dashboard console grep sed awk
echo wget curl curlimages busybox bitnami bitnamilegacy provectuslabs runc snapshotter libexec cdi crio podman community bridge ipvlan macvlan null none overlay overlayfs vfs request requests
response page pages each every any then else what jdbc pathprefix xforwarded headers header links groups group actuator realm sub pub publisher subscriber object level levels plaintext sasl
interval count number max min avg sum total buffer pool thread threads heap memory opts options args params timezone tz utc locale charset utf8 encoding
certificate authority ca trust services inc ltd corporation co llc gmbh public global g1 g2 g3 g4 r1 r2 r3 r4 x1 x2 e1 e2 rsa ecc sha256 sha384 ev ov dv cn ou o
`)

// vague are words that are plain in a sentence, and tell what somebody's work is about where they are part
// of a name: user-service, order_events.
var vague = set(`
user users report reports reporting event events message messages messaging notification notifications notify member members document documents order orders ordering ordered
transaction transactions transfer transfers ticket tickets customer customers account accounts account organization owner ownership review reviews media picture pictures personal
quote quotes offer offers offered contract contracts identity profile profiles schedule schedules calendar chat audit catalog location locations address addresses price stock store stores
shift shifts point points register registration signature subscription subscriptions subscriber subscribers search searches people person page pages record records plan plans license
region regions region track group groups activity activities delivery delivered claim claims balance balances mail mails alarm alarms alert alerts announcements annotation statistics stats
survey studio material policy policies asset assets course channel channels content contents comment comments feature features part parts product products item items line lines
kullanıcı kullanici rapor mesaj mesajlar kayıt kayit oturum sayfa
`)

// plain tells whether a name may be told: it is made of everyday words, none of them vague.
func plain(name string) bool {
	if !Everyday(name) {
		return false
	}
	words := splitWords(name)
	for _, w := range words {
		if len(words) > 1 && vague[w] {
			return false
		}
	}
	return true
}

// makers are of adapters, VPNs, proxies and certificates: which one it is may be the whole answer.
var makers = regexp.MustCompile(`(?i)\b(?:cisco|anyconnect|secure client|fortinet|forti\w*|palo alto|globalprotect|pangp|check ?point|zscaler|netskope|pulse secure|ivanti|juniper|sonicwall|sophos|barracuda|f5|big-ip|openvpn|wireguard|tailscale|zerotier|nordvpn|nordlynx|proton\w*|cloudflare|warp|citrix|hyper-v|vmware|virtualbox|intel|realtek|broadcom|qualcomm|killer|mediatek|microsoft|windows|google|digicert|let's encrypt|isrg|sectigo|comodo|globalsign|entrust|godaddy|amazon|starfield|verisign|thawte|geotrust|baltimore|usertrust|squid|blue ?coat|symantec|forcepoint|mcafee|kaspersky|eset|avast|avg|bitdefender|trend micro|fiddler|charles|docker|wsl)\b`)

// Everyday tells whether a name is made of such words alone: api-gateway, redis_data, order-1 is not.
func Everyday(name string) bool { return everyday[strings.ToLower(name)] || everydayWords(name) }

func everydayWords(name string) bool {
	any := false
	for _, w := range splitWords(name) {
		any = true
		if len(w) > 1 && !everyday[w] {
			return false
		}
	}
	return any || strings.TrimFunc(name, func(r rune) bool { return !unicode.IsLetter(r) }) == ""
}

// splitWords gives a name's words in small letters, without digits: dbPassword, DB_PASSWORD2.
func splitWords(name string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			out = append(out, strings.ToLower(b.String()))
			b.Reset()
		}
	}
	small := false
	for _, r := range name {
		if !unicode.IsLetter(r) {
			flush()
			small = false
			continue
		}
		if unicode.IsUpper(r) && small {
			flush()
		}
		small = unicode.IsLower(r)
		b.WriteRune(r)
	}
	flush()
	return out
}
