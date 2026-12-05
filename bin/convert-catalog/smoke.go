package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/stefanjarina/sda/internal/catalog"
	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/config"
)

// smoke runs `up --wait` + `down --volumes` for every service whose image is
// already pulled, on random host ports, prefix sdasmoke and network
// sdasmoke-net (removed at the end). It never pulls.
func smoke(services []v1Service, only string) error {
	dir, err := os.MkdirTemp("", "sda-smoke-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if _, err := config.Initialize(filepath.Join(dir, config.GlobalFileName), catalog.Embedded(), "smoke"); err != nil {
		return err
	}
	g := config.DefaultGlobal()
	g.Dir, g.Prefix, g.Network = dir, "sdasmoke", "sdasmoke-net"
	e, err := compose.New(&g)
	if err != nil {
		return err
	}
	e.CacheDir = filepath.Join(dir, ".cache")
	defer exec.Command("docker", "network", "rm", "sdasmoke-net").Run()
	if _, err := e.EnsureNetwork(g.Network); err != nil {
		return err
	}
	for _, s := range services {
		if only != "" && !strings.Contains(","+only+",", ","+s.Name+",") {
			continue
		}
		image := s.Docker.ImageName + ":" + s.DefaultVersion
		if exec.Command("docker", "image", "inspect", image).Run() != nil {
			fmt.Printf("%-16s SKIP  image %s not pulled\n", s.Name, image)
			continue
		}
		svc, _ := config.LoadService(dir, s.Name)
		p, err := e.Prepare(svc, nil)
		if err != nil {
			return err
		}
		if _, _, err := e.ResolvePorts(p, config.PortConflictRandom); err != nil {
			fmt.Printf("%-16s FAIL  ports: %v\n", s.Name, err)
			continue
		}
		var out bytes.Buffer
		e.Stdout, e.Stderr = &out, &out
		start := time.Now()
		upErr := e.Up(p, compose.UpOptions{Wait: true})
		took := time.Since(start).Round(time.Second)
		health := ""
		if ps, err := e.Ps(p); err == nil && len(ps) > 0 {
			health = ps[0].State + "/" + ps[0].Health
		}
		if upErr != nil {
			logs, _ := exec.Command("docker", append([]string{"compose"}, p.Args("logs", "--tail", "15")[1:]...)...).CombinedOutput()
			out.Write(logs)
		}
		_ = e.Down(p, true)
		if upErr != nil {
			fmt.Printf("%-16s FAIL  %s %s: %v\n%s\n", s.Name, took, health, upErr, lastLines(out.String(), 25))
			continue
		}
		fmt.Printf("%-16s OK    %s %s\n", s.Name, took, health)
	}
	return nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return "    " + strings.Join(lines, "\n    ")
}
