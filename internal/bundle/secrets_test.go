package bundle

import (
	"strings"
	"testing"
)

func TestSecretName(t *testing.T) {
	cases := map[string]bool{
		"DB_PASSWORD": true, "dbPassword": true, "PGPASS": true, "SIFRE": true, "ŞİFRE": true, "db_şifresi": true, "GIZLI_ANAHTAR": true,
		"PAROLA": true, "JWT_SECRET": true, "API_KEY": true, "ApiKey": true, "AWS_ACCESS_KEY_ID": true, "requirepass": true,
		"_authToken": true, "ENCRYPTION_KEY": true, "spring.datasource.password": true, "ERISIM_JETONU": true, "PASSWORD_2": true,
		"POSTGRES_PASSWORD_FILE": false, "TOKEN_TTL": false, "parse.key": false, "PUBLIC_KEY": false, "PRIMARY_KEY": false,
		"KEY_SERIALIZER": false, "BYPASS": false, "PORT": false, "USER": false, "MONKEY": false, "key": false, "password-stdin": false, "": false,
	}
	for name, want := range cases {
		if got, _ := secretName(name); got != want {
			t.Errorf("secretName(%q) = %v, want %v", name, got, want)
		}
	}
}

// Each text's secrets, taken out, and what stays of it.
func TestScanFile(t *testing.T) {
	cases := []struct{ name, kind, in, out string }{
		{"env", kindEnv, "A=1\nDB_PASSWORD=hunter2 # note\nexport API_KEY='k\"1'\nSIFRE=\"g i z\"\nEMPTY_TOKEN=\r\nJWT_SECRET=x1\r\n",
			"A=1\nDB_PASSWORD= # note\nexport API_KEY=''\nSIFRE=\"\"\nEMPTY_TOKEN=\r\nJWT_SECRET=\r\n"},
		{"address", kindEnv, "DATABASE_URL=postgres://app:s3cr3t@db:5432/shop\nR=redis://:p%40ss@r:6379/0\nM=mongodb://u:p@ss@h1,h2/x\nH=http://host:80/a@b\nW=amqp://u:p1x@a,amqp://u:p2x@b\n",
			"DATABASE_URL=postgres://app:@db:5432/shop\nR=redis://:@r:6379/0\nM=mongodb://u:@h1,h2/x\nH=http://host:80/a@b\nW=amqp://u:@a,amqp://u:@b\n"},
		{"connection strings", kindEnv, "A=jdbc:postgresql://db/x?user=u&password=pw1&ssl=true\nB=Server=db;User Id=sa;Password=P@ss1;Encrypt=no\n",
			"A=jdbc:postgresql://db/x?user=u&password=&ssl=true\nB=Server=db;User Id=sa;Password=;Encrypt=no\n"},
		{"comment", kindEnv, "# DB_PASSWORD=old1\n# the password is in the vault\n#PORT=1\n", "# DB_PASSWORD=\n# the password is in the vault\n#PORT=1\n"},
		{"switches and paths", kindEnv, "DB_PASSWORD_FILE=/run/secrets/x\nX_SECRET=${OTHER}\nY_PASSWORD=/run/secrets/y\nMAX_TOKENS=4096\nS3_ACCESS_KEY=${ROOT_USER:-minioadmin}\nMINIO_ACCESS_KEY=minioadmin\nUSE_TOKEN=true\n", ""},
		{"known forms", kindEnv, "X=ghp_abcdefghijklmnopqrstuvwxyz0123456789\nY=AKIAABCDEFGHIJKLMNOP\nadmin=u:$apr1$abcdefgh$ijklmnopqrstuvwxyz\n", "X=\nY=\nadmin=u:\n"},
		{"npmrc", kindProps, "registry=https://r.example.com/\n//r.example.com/:_authToken=abc123\n//r.example.com/:_password=\"eHg=\"\n",
			"registry=https://r.example.com/\n//r.example.com/:_authToken=\n//r.example.com/:_password=\"\"\n"},
		{"redis.conf", kindConf, "port 6379\nrequirepass hunter2\nuser app on >pw1 ~* +@all\n", "port 6379\nrequirepass \nuser app on > ~* +@all\n"},
		{"compose", kindCompose, `# old: password=abc1
services:
  db:
    image: postgres:16 # keep me
    environment:
      POSTGRES_PASSWORD: "hun\"ter2"
      POSTGRES_USER: postgres
      POSTGRES_PASSWORD_FILE: /run/secrets/db
      REF: ${DB_PASSWORD}
      DEF: ${DB_PASSWORD:-fallback1}
      NUM_PASSWORD: 123456
      T: &pw !!str secret-anchor
      SIFRE: 'it''s'
  api:
    environment:
      - API_TOKEN=a b&c
      - PORT=80
      - DATABASE_URL=postgres://u:pw1@db/x
    command: ["redis-server", "--requirepass", "pw2", "--port", "1"]
    healthcheck: {test: ["CMD", "redis-cli", "-a", "pw3", "ping"]}
    entrypoint: redis-server --requirepass pw4 --save ''
    labels:
      traefik.http.middlewares.a.basicauth.users: "admin:$$apr1$$abcdefgh$$ijklmnopqrst"
secrets:
  db_password: {file: ./x.txt}
x-key: |
  -----BEGIN PRIVATE KEY-----
  AAAA
  -----END PRIVATE KEY-----
`, `# old: password=
services:
  db:
    image: postgres:16 # keep me
    environment:
      POSTGRES_PASSWORD: ""
      POSTGRES_USER: postgres
      POSTGRES_PASSWORD_FILE: /run/secrets/db
      REF: ${DB_PASSWORD}
      DEF: ${DB_PASSWORD:-}
      NUM_PASSWORD: 
      T: &pw !!str secret-anchor
      SIFRE: ''
  api:
    environment:
      - API_TOKEN=
      - PORT=80
      - DATABASE_URL=postgres://u:@db/x
    command: ["redis-server", "--requirepass", "", "--port", "1"]
    healthcheck: {test: ["CMD", "redis-cli", "-a", "", "ping"]}
    entrypoint: redis-server --requirepass  --save ''
    labels:
      traefik.http.middlewares.a.basicauth.users: "admin:"
secrets:
  db_password: {file: ./x.txt}
x-key: |
  
`},
		{"json", kindJSON, `{"clientSecret": "a\"b1", "port": 80, "password": 123456, "credentials": [{"type": "password", "value": "pw"}], "accessTokenLifespan": 300, "publicKey": "MII"}`,
			`{"clientSecret": "", "port": 80, "password": , "credentials": [{"type": "password", "value": ""}], "accessTokenLifespan": 300, "publicKey": "MII"}`},
		{"xml", kindXML, "<server><username>u</username><password>p1x</password></server>", "<server><username>u</username><password></password></server>"},
		{"dockerfile", kindShell, "FROM x\nENV DB_PASSWORD=pw1 PORT=80\nRUN curl -u me:pw2 https://x\nARG TOKEN\nENV JAVA_OPTS=-Ddb.password=pw3\nRUN x --token $TOKEN\n",
			"FROM x\nENV DB_PASSWORD= PORT=80\nRUN curl -u me: https://x\nARG TOKEN\nENV JAVA_OPTS=-Ddb.password=\nRUN x --token $TOKEN\n"},
		{"sql", kindSQL, "CREATE USER a WITH PASSWORD 'p''w';", "CREATE USER a WITH PASSWORD '';"},
		{"code", kindText, "const password = \"s3cr3t!\"; p = request.password; password = getPassword();\napiKey =\n  'q1w2'", "const password = \"\"; p = request.password; password = getPassword();\napiKey =\n  ''"},
	}
	for _, c := range cases {
		hits, broken := scanFile(c.kind, c.in, true)
		if broken {
			t.Errorf("%s: broken", c.name)
		}
		var b strings.Builder
		at := 0
		for _, h := range hits {
			b.WriteString(c.in[at:h.start])
			at = h.end
		}
		b.WriteString(c.in[at:])
		want := c.out
		if want == "" {
			want = c.in
		}
		if b.String() != want {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, b.String(), want)
		}
	}
}

// A file that is not the workspace's settings: a name alone is a question, and a text for people none.
func TestScanOtherFiles(t *testing.T) {
	hits, _ := scanFile(kindJSON, `{"password": "Şifre", "token": "Your token", "dbPassword": "x1y2"}`, false)
	if len(hits) != 1 || hits[0].unsure != whyName || hits[0].value != "x1y2" {
		t.Errorf("%+v", hits)
	}
	hits, _ = scanFile(kindEnv, "LICENSE=8f3kd92ksl20dkfj29dk2lsk\nIMAGE_TAG=8f3kd92ksl20dkfj29dk2lsk\nID=3f2504e0-4f89-11d3-9a0c-0305e82c3301\n", true)
	if len(hits) != 1 || hits[0].unsure != whyRandom || hits[0].name != "LICENSE" {
		t.Errorf("%+v", hits)
	}
}
