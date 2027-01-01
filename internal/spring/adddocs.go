package spring

import (
	"errors"
	"slices"
	"strings"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/i18n"
)

// docsLine is the springdoc that goes with a line of Spring Boot, and what it needs. Each was tried with an
// app of that line. Its own pom leaves the versions to its parents, so they are written out here.
type docsLine struct {
	major, minor int // the first version of Spring Boot it is for
	springdoc    string
	swagger      string
	lang         string // commons-lang3
	activation   string
	validation   string
	bind         string
	more         []artifact
}

const jackson2, jackson3 = "com.fasterxml.jackson", "tools.jackson"

// The newest first.
var docsLines = []docsLine{
	{4, 2, "3.3.0", "3.0.0", "3.21.0", "2.1.4", "3.1.1", "4.0.5", []artifact{{"org.snakeyaml", "snakeyaml-engine", "3.0.1"}}},
	{4, 1, "3.2.1", "3.0.0", "3.20.0", "2.1.4", "3.1.1", "4.0.5", []artifact{{"org.snakeyaml", "snakeyaml-engine", "3.0.1"}}},
	// Its swagger reads with Jackson 2, which this Spring Boot no longer has.
	{4, 0, "3.0.1", "2.2.41", "3.19.0", "2.1.4", "3.1.1", "4.0.4", []artifact{
		{jackson2 + ".core", "jackson-core", "2.20.1"}, {jackson2 + ".core", "jackson-databind", "2.20.1"}, {jackson2 + ".core", "jackson-annotations", "2.20"},
		{jackson2 + ".dataformat", "jackson-dataformat-yaml", "2.20.1"}, {jackson2 + ".datatype", "jackson-datatype-jsr310", "2.20.1"},
	}},
	{3, 5, "2.8.14", "2.2.38", "3.17.0", "2.1.4", "3.0.2", "4.0.4", nil},
	{3, 4, "2.8.6", "2.2.29", "3.17.0", "2.1.4", "3.0.2", "4.0.4", nil},
	{3, 3, "2.6.0", "2.2.22", "3.14.0", "2.1.3", "3.0.2", "4.0.2", nil},
	{3, 2, "2.5.0", "2.2.21", "3.13.0", "2.1.3", "3.0.2", "4.0.2", nil},
	{3, 1, "2.2.0", "2.2.15", "3.12.0", "2.1.3", "3.0.2", "4.0.2", nil},
	{3, 0, "2.1.0", "2.2.9", "3.12.0", "2.1.2", "3.0.2", "4.0.1", nil},
	{2, 0, "1.8.0", "2.2.20", "3.12.0", "1.2.2", "2.0.2", "2.3.3", nil},
}

func errCannotAddDocs() error {
	return errors.New(i18n.T("Rıhtım has no springdoc for this service. Add it to the project instead"))
}

// docsParts are the libraries that tell the requests of an app of this Spring Boot with these libraries; nil:
// there are none for it.
func docsParts(version string, have []string) []artifact {
	major, minor := release(version)
	i := slices.IndexFunc(docsLines, func(l docsLine) bool { return l.major == major && minor >= l.minor })
	kind := webKind(have)
	if i < 0 || kind == "" {
		return nil
	}
	l := docsLines[i]
	var out []artifact
	jakarta := "" // its swagger says so in its name while there is another
	if major == 2 {
		out = []artifact{{"org.springdoc", "springdoc-openapi-common", l.springdoc}, {"org.springdoc", "springdoc-openapi-" + kind + "-core", l.springdoc}}
	} else {
		out = []artifact{{"org.springdoc", "springdoc-openapi-starter-common", l.springdoc}, {"org.springdoc", "springdoc-openapi-starter-" + kind + "-api", l.springdoc}}
		if majorOf(l.swagger) == "2" {
			jakarta = "-jakarta"
		}
	}
	for _, name := range []string{"annotations", "core", "models"} {
		out = append(out, artifact{"io.swagger.core.v3", "swagger-" + name + jakarta, l.swagger})
	}
	out = append(out, artifact{"org.apache.commons", "commons-lang3", l.lang},
		artifact{"jakarta.activation", "jakarta.activation-api", l.activation},
		artifact{"jakarta.validation", "jakarta.validation-api", l.validation},
		artifact{"jakarta.xml.bind", "jakarta.xml.bind-api", l.bind})
	out = append(out, l.more...)
	if slices.ContainsFunc(l.more, func(a artifact) bool { return a.name == "jackson-dataformat-yaml" }) {
		return out
	}
	// Of the app's own Jackson: another version's would not go with it.
	for _, file := range have {
		switch v := jarVersion(file, "jackson-databind"); majorOf(v) {
		case "3":
			if major >= 4 {
				return append(out, artifact{jackson3 + ".dataformat", "jackson-dataformat-yaml", v})
			}
		case "2":
			if major < 4 {
				return append(out, artifact{jackson2 + ".dataformat", "jackson-dataformat-yaml", yamlOf(v)})
			}
		}
	}
	return nil
}

// yamlOf: a fixed databind (2.13.4.2) has no yaml of its own.
func yamlOf(databind string) string {
	p := strings.Split(databind, ".")
	return strings.Join(p[:min(len(p), 3)], ".")
}

// webKind is the way the app answers requests; with both there, Spring Boot takes webmvc.
func webKind(libs []string) string {
	for _, kind := range []string{"webmvc", "webflux"} {
		if slices.ContainsFunc(libs, func(f string) bool { return jarVersion(f, "spring-"+kind) != "" }) {
			return kind
		}
	}
	return ""
}

// CanAddDocs tells whether springdoc can be given to the service. added: something else was already, so its
// command takes more libraries.
func CanAddDocs(d docker.ContainerDetails, app App, libs []string, added bool) bool {
	return docsParts(app.Version, libs) != nil && (added || CanAdd(d, app))
}
