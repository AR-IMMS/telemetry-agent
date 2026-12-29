package discovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/moby/moby/api/types/container"
	moby "github.com/moby/moby/client"
)

const (
	defaultLinuxDockerEndpoint   = "unix:///var/run/docker.sock"
	defaultWindowsDockerEndpoint = "npipe:////./pipe/docker_engine"
	dockerScanTimeout            = 3 * time.Second
)

// DockerContainerSummary is the narrow metadata read from running containers.
// Environment variables and mounts are intentionally excluded.
type DockerContainerSummary struct {
	Name  string
	Image string
	Ports []int
}

// DockerScanner lists running containers and reports whether the Docker daemon is accessible.
type DockerScanner func(ctx context.Context) (access string, containers []DockerContainerSummary, err error)

// DefaultDockerScanner queries the local Docker daemon via AR_IMMS_DOCKER_ENDPOINT
// or the OS default socket/pipe.
func DefaultDockerScanner(ctx context.Context) (string, []DockerContainerSummary, error) {
	endpoint := strings.TrimSpace(os.Getenv("AR_IMMS_DOCKER_ENDPOINT"))
	if endpoint == "" {
		if runtime.GOOS == "windows" {
			endpoint = defaultWindowsDockerEndpoint
		} else if runtime.GOOS == "linux" {
			endpoint = defaultLinuxDockerEndpoint
		} else {
			return DockerAccessUnavailable, nil, nil
		}
	}
	client, err := moby.New(moby.WithHost(endpoint))
	if err != nil {
		return DockerAccessUnavailable, nil, err
	}
	defer func() { _ = client.Close() }()

	scanCtx, cancel := context.WithTimeout(ctx, dockerScanTimeout)
	defer cancel()
	res, err := client.ContainerList(scanCtx, moby.ContainerListOptions{All: false})
	if err != nil {
		return classifyDockerError(err), nil, err
	}
	out := make([]DockerContainerSummary, 0, len(res.Items))
	for _, item := range res.Items {
		out = append(out, summarizeContainer(item))
	}
	return DockerAccessAccessible, out, nil
}

func summarizeContainer(item container.Summary) DockerContainerSummary {
	name := ""
	if len(item.Names) > 0 {
		name = strings.TrimPrefix(strings.TrimSpace(item.Names[0]), "/")
	}
	portSet := make(map[int]struct{})
	for _, p := range item.Ports {
		if p.PublicPort > 0 {
			portSet[int(p.PublicPort)] = struct{}{}
		} else if p.PrivatePort > 0 {
			portSet[int(p.PrivatePort)] = struct{}{}
		}
	}
	var ports []int
	if len(portSet) > 0 {
		ports = make([]int, 0, len(portSet))
		for p := range portSet {
			ports = append(ports, p)
		}
		slices.Sort(ports)
	}
	return DockerContainerSummary{
		Name:  truncateString(name, 128),
		Image: SanitizeImage(item.Image),
		Ports: ports,
	}
}

func classifyDockerError(err error) string {
	if err == nil {
		return DockerAccessAccessible
	}
	if errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) {
		return DockerAccessPermissionDenied
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "permission denied") || strings.Contains(lower, "access is denied") {
		return DockerAccessPermissionDenied
	}
	return DockerAccessUnavailable
}

func endpointHintFromPorts(stack string, ports []int) string {
	if len(ports) == 0 {
		return defaultEndpointForStack(stack)
	}
	preferred := 0
	switch stack {
	case StackPostgreSQL:
		preferred = 5432
	case StackMongoDB:
		preferred = 27017
	case StackRedis:
		preferred = 6379
	case StackMySQL:
		preferred = 3306
	case StackNginx:
		preferred = 80
	case StackKafka:
		preferred = 9092
	}
	for _, p := range ports {
		if p == preferred {
			return fmt.Sprintf("127.0.0.1:%d", p)
		}
	}
	return fmt.Sprintf("127.0.0.1:%d", ports[0])
}
