package gtfs

import (
	"archive/zip"
	"bytes"
	"testing"

	"motus/internal/feed"
)

func archive(t *testing.T, replacements map[string]string) []byte {
	t.Helper()
	files := map[string]string{
		"routes.txt": "route_id,route_short_name,route_long_name,route_type\nr1,9,Fixture line,3\nr2,9,Fixture trolley,800\n",
		"trips.txt":  "route_id,trip_id,shape_id\nr1,t1,s1\nr2,t2,s2\n",
		"stops.txt":  "stop_id,stop_name,stop_lat,stop_lon\np1,Fixture stop,54.69,25.28\n",
		"shapes.txt": "shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence\ns1,54.7,25.3,2\ns1,54.69,25.28,1\ns2,54.69,25.28,1\ns2,54.68,25.27,2\n",
	}
	for name, body := range replacements {
		if body == "" {
			delete(files, name)
		} else {
			files[name] = body
		}
	}
	var buffer bytes.Buffer
	z := zip.NewWriter(&buffer)
	for name, body := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestStaticGeometryAndEnrichment(t *testing.T) {
	n, err := Parse(archive(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Routes) != 2 || len(n.Stops) != 1 || len(n.Shapes) != 2 || n.TripCount != 2 {
		t.Fatalf("bad counts %+v", n)
	}
	if n.Shapes[0].Points[0] != [2]float64{54.69, 25.28} {
		t.Fatal("shape sequence not sorted")
	}
	r, ok := n.Match(feed.Vehicle{TripID: "t2", Mode: "bus", Route: "9"})
	if !ok || r.ID != "r2" || r.Mode != "trolleybus" {
		t.Fatal("exact trip match failed")
	}
	r, ok = n.Match(feed.Vehicle{Mode: "bus", Route: "9"})
	if !ok || r.ID != "r1" {
		t.Fatal("unique route fallback failed")
	}
}

func TestAmbiguousFallbackDoesNotGuess(t *testing.T) {
	n, err := Parse(archive(t, map[string]string{"routes.txt": "route_id,route_short_name,route_long_name,route_type\nr1,9,Fixture,3\nr2,9,Fixture other,3\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := n.Match(feed.Vehicle{Mode: "bus", Route: "9"}); ok {
		t.Fatal("ambiguous route was guessed")
	}
}

func TestGTFSRejectsMissingAndInvalidEntries(t *testing.T) {
	for _, r := range []map[string]string{{"trips.txt": ""}, {"routes.txt": "bad,header\nx,y\n"}, {"shapes.txt": "shape_id,shape_pt_lat,shape_pt_lon,shape_pt_sequence\ns,NaN,25,1\n"}} {
		if _, err := Parse(archive(t, r)); err == nil {
			t.Fatal("invalid ZIP accepted")
		}
	}
	if _, err := Parse([]byte("not zip")); err == nil {
		t.Fatal("non ZIP accepted")
	}
}

func TestNilNetworkMatch(t *testing.T) {
	var n *Network
	if _, ok := n.Match(feed.Vehicle{}); ok {
		t.Fatal("nil match")
	}
}
