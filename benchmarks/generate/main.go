// Command generate writes deterministic synthetic AWS Config workloads.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type workload struct {
	count, resources, batch int
	dir                     string
}

func main() {
	var w workload
	flag.IntVar(&w.count, "observations", 1000, "total number of AWS Config observations (1–1,000,000)")
	flag.IntVar(&w.resources, "resources", 100, "number of distinct synthetic VPCs")
	flag.IntVar(&w.batch, "batch", 10000, "observations per file")
	flag.StringVar(&w.dir, "output", "", "new local output directory")
	flag.Parse()
	if err := w.write(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func (w workload) write() error {
	if w.count < 1 || w.count > 1_000_000 || w.resources < 1 || w.resources > min(w.count, 100_000) ||
		w.batch < 1 || w.batch > 20_000 || w.dir == "" {
		return errors.New("invalid workload: choose 1–1,000,000 observations, 1–100,000 resources within the observation count, 1–20,000 per batch, and a new output directory")
	}
	if err := os.Mkdir(w.dir, 0o700); err != nil {
		return err
	}
	for first := 0; first < w.count; first += w.batch {
		path := filepath.Join(w.dir, fmt.Sprintf("config-%06d.json", first/w.batch))
		if err := w.file(path, first, min(first+w.batch, w.count)); err != nil {
			return err
		}
	}
	return nil
}

func (w workload) file(path string, start, end int) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := bufio.NewWriter(f)
	if _, err := buf.WriteString("{\"configurationItems\":[\n"); err != nil {
		return err
	}
	enc := json.NewEncoder(buf)
	zero := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC)
	for i := start; i < end; i++ {
		if i > start {
			if err := buf.WriteByte(','); err != nil {
				return err
			}
		}
		resource := i % w.resources
		step := i / w.resources
		id := fmt.Sprintf("vpc-%017x", resource)
		record := map[string]any{
			"version":                      "1.3",
			"awsAccountId":                 "111122223333",
			"awsRegion":                    "us-east-1",
			"configurationItemCaptureTime": zero.Add(time.Duration(step) * time.Minute),
			"configurationItemStatus":      "OK",
			"configurationStateId":         strconv.Itoa(step + 1),
			"resourceType":                 "AWS::EC2::VPC",
			"resourceId":                   id,
			"relationships":                []any{},
			"tags":                         map[string]string{"Environment": "synthetic-benchmark"},
			"configuration": map[string]any{
				"vpcId": id, "cidrBlock": fmt.Sprintf("10.%d.%d.0/24", (resource/256)%256, resource%256),
				"state": "available", "isDefault": false, "enableDnsHostnames": step%2 == 0,
			},
		}
		if err := enc.Encode(record); err != nil {
			return err
		}
	}
	if _, err := buf.WriteString("]}\n"); err != nil {
		return err
	}
	return buf.Flush()
}
