package stack

import (
	"reflect"
	"testing"
)

func TestPlanOf(t *testing.T) {
	data := []byte(`{
	  "services": {
	    "db": {"volumes": [
	      {"type": "volume", "source": "pgdata", "target": "/var/lib/postgresql/data"},
	      {"type": "volume", "source": "shared", "target": "/shared"},
	      {"type": "volume", "source": "ext", "target": "/ext"},
	      {"type": "bind", "source": "/home/me/init", "target": "/docker-entrypoint-initdb.d"}
	    ]},
	    "api": {"volumes": [{"type": "volume", "source": "shared", "target": "/data"}]}
	  },
	  "volumes": {
	    "pgdata": {"name": "proj_pgdata"},
	    "shared": {"name": "proj_shared"},
	    "ext": {"name": "outside", "external": true}
	  }
	}`)
	plan, err := planOf(data, "db")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.remove, []string{"proj_pgdata"}) {
		t.Errorf("remove = %v", plan.remove)
	}
	if plan.why["proj_shared"] != "mounted by api too" {
		t.Errorf("shared: %q", plan.why["proj_shared"])
	}
	if plan.why["outside"] == "" {
		t.Errorf("external kept: %v", plan.why)
	}
	if plan, _ := planOf(data, "nope"); len(plan.remove) != 0 {
		t.Errorf("unknown service: %v", plan.remove)
	}
}

func TestStackPlanOf(t *testing.T) {
	data := []byte(`{
	  "services": {"db": {"volumes": [{"type": "volume", "source": "pgdata", "target": "/data"}]}},
	  "volumes": {
	    "pgdata": {"name": "proj_pgdata"},
	    "uploads": {"name": "proj_uploads"},
	    "ext": {"name": "outside", "external": true}
	  }
	}`)
	plan, err := stackPlanOf(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.remove, []string{"proj_pgdata", "proj_uploads"}) {
		t.Errorf("remove = %v", plan.remove)
	}
	if plan.why["outside"] == "" || len(plan.why) != 1 {
		t.Errorf("kept = %v", plan.why)
	}
}

func TestPlanAdd(t *testing.T) {
	plan := volumePlan{remove: []string{"a"}, why: map[string]string{"k": "shared"}}
	plan.add([]string{"a", "k", "anon1"})
	if !reflect.DeepEqual(plan.remove, []string{"a", "anon1"}) {
		t.Errorf("remove = %v", plan.remove)
	}
}
