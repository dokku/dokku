package registry

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/dokku/dokku/plugins/common"
)

// appImageRepositories returns the normalized image repositories used by an app
func appImageRepositories(appName string) []string {
	repositories := []string{}
	candidates := []string{
		common.GetAppImageRepo(appName),
		getRegistryServerForApp(appName) + reportComputedImageRepo(appName),
	}
	for _, candidate := range candidates {
		repository, err := common.NormalizeImageRepository(candidate)
		if err != nil {
			continue
		}
		repositories = append(repositories, repository)
	}
	return repositories
}

// appUsesImageRepository returns whether an app uses a normalized image repository
func appUsesImageRepository(appName string, repository string) bool {
	for _, candidate := range appImageRepositories(appName) {
		if candidate == repository {
			return true
		}
	}
	return false
}

// ImageRepoOwner returns an app other than excludeApp that uses the image repository
// of the given image reference, or an empty string when there is none
func ImageRepoOwner(image string, excludeApp string) (string, error) {
	repository, err := common.NormalizeImageRepository(image)
	if err != nil {
		return "", err
	}

	apps, err := common.UnfilteredDokkuApps()
	if err != nil {
		if errors.Is(err, common.NoAppsExist) {
			return "", nil
		}
		return "", err
	}

	workers, err := common.ResolveParallelCount(-1)
	if err != nil {
		return "", err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	jobs := make(chan string)
	var once sync.Once
	var wg sync.WaitGroup
	owner := ""
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for appName := range jobs {
				if appUsesImageRepository(appName, repository) {
					once.Do(func() {
						owner = appName
						cancel()
					})
				}
			}
		}()
	}

feed:
	for _, appName := range apps {
		if appName == excludeApp {
			continue
		}
		select {
		case jobs <- appName:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	return owner, nil
}

// validateImageRepositoryForApp errors when an image repository is used by another app
func validateImageRepositoryForApp(appName string, image string) error {
	owner, err := ImageRepoOwner(image, appName)
	if err != nil {
		return err
	}
	if owner != "" {
		return fmt.Errorf("Image repository %s belongs to another app", image)
	}
	return nil
}

// ValidateAppImageRepository errors when the computed image repository of an app is used by another app
func ValidateAppImageRepository(appName string) error {
	return validateImageRepositoryForApp(appName, getRegistryServerForApp(appName)+reportComputedImageRepo(appName))
}

// TriggerPreBuild validates the computed image repository of an app before it is built
func TriggerPreBuild(appName string) error {
	return ValidateAppImageRepository(appName)
}

// TriggerImageRepoOwner outputs an app other than the given app that uses the image repository
func TriggerImageRepoOwner(image string, appName string) error {
	owner, err := ImageRepoOwner(image, appName)
	if err != nil {
		return err
	}
	if owner != "" {
		fmt.Println(owner)
	}
	return nil
}
