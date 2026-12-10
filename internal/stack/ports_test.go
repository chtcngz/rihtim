package stack

import (
	"reflect"
	"testing"
)

func TestComposePorts(t *testing.T) {
	got, err := composePorts(`
services:
  gateway:
    ports: ["80:80", "127.0.0.1:8090:8080/tcp"]
  postgres:
    ports:
      - "5432:5432"
      - 9000
  kafka:
    ports:
      - target: 9092
        published: "29092"
  range:
    ports: ["7000-7002:7000-7002"]
  random:
    ports: ["3000"]
`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{80: "gateway", 8090: "gateway", 5432: "postgres", 29092: "kafka", 7000: "range", 7001: "range", 7002: "range"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}
