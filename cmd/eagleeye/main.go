// eagleeye is the command line: onboard an app from its repo's .eagleeye/ folder, or validate a
// local one.
//
//	eagleeye validate [dir]                    check a local .eagleeye/ folder (default ./.eagleeye)
//	eagleeye onboard <gitlab project> [flags]  validate the project's .eagleeye/ and register the App
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/openshiftkraft/eagleeye/api/v1alpha1"
	"github.com/openshiftkraft/eagleeye/internal/api"
	"github.com/openshiftkraft/eagleeye/internal/gitlab"
	"github.com/openshiftkraft/eagleeye/internal/onboard"
	"github.com/openshiftkraft/eagleeye/internal/workflow"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "validate":
		err = validate(os.Args[2:])
	case "onboard":
		err = onboardCmd(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "eagleeye:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: eagleeye validate [--templates dir] [dir] | eagleeye onboard <gitlab project> [--namespace ns] [--ref main] [--name app] [--force]")
	os.Exit(2)
}

// printResult shows what a definition resolves to, or what is wrong with it.
func printResult(res onboard.Result) error {
	if len(res.Errors) > 0 {
		fmt.Println("Invalid:")
		for _, e := range res.Errors {
			for _, line := range strings.Split(e.Error(), "\n") {
				fmt.Println("  -", line)
			}
		}
		return errors.New("the definition does not validate")
	}
	wf := res.Workflow.Spec
	fmt.Printf("Valid. Workflow conducted by %s:\n", wf.Conductor)
	for _, s := range wf.AppSteps {
		b := s.Run
		what := "run"
		if s.Gate != nil {
			b, what = s.Gate, "gate"
		}
		on := ""
		if b != nil {
			on = fmt.Sprintf("%s on %s %v", what, b.Engine, b.Ref)
		}
		fmt.Printf("  %-10s %s\n", s.Name, on)
	}
	if res.Flow != nil {
		fmt.Printf("Promotion: %s\n", strings.Join(workflow.Order(res.Flow), " → "))
		for _, p := range res.Flow.Spec.Promotions {
			var gates []string
			for _, g := range p.Gates {
				gates = append(gates, fmt.Sprintf("%s (%s on %s)", g.Name, g.Kind, g.Source.Engine))
			}
			fmt.Printf("  %s → %s by %s; gates: %s\n", p.From, p.To, p.By.Engine, strings.Join(gates, ", "))
		}
	}
	return nil
}

func validate(args []string) error {
	fs := flag.NewFlagSet("validate", flag.ExitOnError)
	templates := fs.String("templates", "", "folder of template YAML files (default: the cluster's templates)")
	fs.Parse(args)
	dir := ".eagleeye"
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	files := onboard.Files{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil {
			files[path.Join(".eagleeye", e.Name())] = string(b)
		}
	}
	tmpl, err := loadTemplates(*templates)
	if err != nil {
		return err
	}
	abs, _ := filepath.Abs(dir)
	project := filepath.Base(filepath.Dir(abs))
	app := &v1alpha1.App{Spec: v1alpha1.AppSpec{GitlabPath: project, Source: &v1alpha1.AppSource{GitlabProject: project}}}
	app.Name = project
	return printResult(onboard.Sync(context.Background(), files, tmpl, app))
}

// loadTemplates reads the templates from a folder, or else from the cluster (kubeconfig).
func loadTemplates(dir string) (*onboard.Templates, error) {
	if dir != "" {
		return onboard.LoadTemplates(os.DirFS(dir))
	}
	cfg, err := config.GetConfig()
	if err != nil {
		return nil, fmt.Errorf("no templates: pass --templates <folder> or log in to a cluster: %w", err)
	}
	scheme := runtime.NewScheme()
	v1alpha1.AddToScheme(scheme)
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return nil, err
	}
	return onboard.ClusterTemplates(context.Background(), c)
}

func onboardCmd(args []string) error {
	fs := flag.NewFlagSet("onboard", flag.ExitOnError)
	ns := fs.String("namespace", "eagleeye-apps", "namespace of the App")
	ref := fs.String("ref", "main", "branch or tag holding .eagleeye/")
	name := fs.String("name", "", "app name (default: the project's last path segment)")
	secretsNS := fs.String("secrets-namespace", "eagleeye-system", "namespace of Secret eagleeye-engine-gitlab (url, token)")
	force := fs.Bool("force", false, "register the App even if its definition does not validate yet")
	if len(args) < 1 {
		usage()
	}
	project := args[0]
	fs.Parse(args[1:])
	ctx := context.Background()

	cfg, err := config.GetConfig()
	if err != nil {
		return err
	}
	scheme := runtime.NewScheme()
	clientgoscheme.AddToScheme(scheme)
	v1alpha1.AddToScheme(scheme)
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}

	// GitLab: EAGLEEYE_GITLAB_URL/TOKEN, else the GitLab engine's Secret
	url, token := os.Getenv("EAGLEEYE_GITLAB_URL"), os.Getenv("EAGLEEYE_GITLAB_TOKEN")
	if url == "" || token == "" {
		var s corev1.Secret
		if err := c.Get(ctx, client.ObjectKey{Namespace: *secretsNS, Name: "eagleeye-engine-gitlab"}, &s); err != nil {
			return fmt.Errorf("no GitLab access: set EAGLEEYE_GITLAB_URL and EAGLEEYE_GITLAB_TOKEN, or create Secret %s/eagleeye-engine-gitlab: %w", *secretsNS, err)
		}
		url, token = string(s.Data["url"]), string(s.Data["token"])
	}
	tmpl, err := onboard.ClusterTemplates(ctx, c)
	if err != nil {
		return err
	}
	app := &v1alpha1.App{Spec: v1alpha1.AppSpec{GitlabPath: project, Source: &v1alpha1.AppSource{GitlabProject: project, Ref: *ref}}}
	app.Name, app.Namespace = path.Base(project), *ns
	if *name != "" {
		app.Name = *name
	}
	fmt.Printf("Reading %s@%s/.eagleeye/\n", project, *ref)
	if err := printResult(onboard.Sync(ctx, &gitlab.Client{BaseURL: url, Token: token}, tmpl, app)); err != nil && !*force {
		return err
	}
	created, err := api.Onboard(ctx, c, api.OnboardRequest{Project: project, Name: app.Name, Ref: *ref, Namespace: *ns})
	if apierrors.IsAlreadyExists(err) {
		fmt.Printf("App %s/%s already exists: the onboarder re-syncs it from %s.\n", *ns, app.Name, project)
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Printf("Registered App %s/%s. The onboarder keeps it in sync; problems show on: oc get eeapp %s -n %s -o yaml\n",
		created.Namespace, created.Name, created.Name, created.Namespace)
	return nil
}
