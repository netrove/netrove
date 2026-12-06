package cli

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"strings"
	"text/tabwriter"

	"github.com/netrove/netrove/pkg/client"
)

func setupCmd() *Command {
	var (
		cf                clientFlags
		code, username    string
		passwordFromStdin bool
	)
	return &Command{
		Name:  "setup",
		Short: "Create the first admin account with the setup code from the controller's log",
		Usage: "--server URL --code CODE --username NAME [--password-stdin]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&code, "code", "", "setup code printed in the controller's log")
			fs.StringVar(&username, "username", "admin", "admin username")
			fs.BoolVar(&passwordFromStdin, "password-stdin", false, "read the password from stdin")
		},
		Run: func(ctx context.Context, env *Env, _ []string) error {
			if code == "" {
				return usageErrorf("--code is required; find it in the controller's log (docker logs netrove)")
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			pw, err := readSecret(env, "New admin password", passwordFromStdin)
			if err != nil {
				return err
			}
			c, err := newAPIClient(resolved{server: r.server, insecure: r.insecure})
			if err != nil {
				return err
			}
			resp, err := c.CompleteSetupWithResponse(ctx, client.SetupRequest{SetupCode: code, Username: username, Password: pw})
			if err != nil {
				return err
			}
			if resp.JSON201 == nil {
				return apiError(resp.Status(), resp.ApplicationproblemJSONDefault, resp.Body)
			}
			if err := saveConfig(env, cliConfig{Server: r.server, Token: resp.JSON201.Token, InsecureSkipTLSVerify: r.insecure}); err != nil {
				return err
			}
			fmt.Fprintf(env.Stdout, "Created admin %q and logged in to %s.\n", resp.JSON201.User.Username, r.server)
			return nil
		},
	}
}

func loginCmd() *Command {
	var (
		cf                clientFlags
		username          string
		passwordFromStdin bool
	)
	return &Command{
		Name:  "login",
		Short: "Log in and save the server and session for later commands",
		Usage: "--server URL --username NAME [--password-stdin]",
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			fs.StringVar(&username, "username", "", "username")
			fs.BoolVar(&passwordFromStdin, "password-stdin", false, "read the password from stdin")
		},
		Run: func(ctx context.Context, env *Env, _ []string) error {
			if username == "" {
				return usageErrorf("--username is required")
			}
			r, err := cf.resolve(env)
			if err != nil {
				return err
			}
			pw, err := readSecret(env, "Password", passwordFromStdin)
			if err != nil {
				return err
			}
			c, err := newAPIClient(resolved{server: r.server, insecure: r.insecure})
			if err != nil {
				return err
			}
			resp, err := c.LoginWithResponse(ctx, client.LoginRequest{Username: username, Password: pw})
			if err != nil {
				return err
			}
			if resp.JSON200 == nil {
				return apiError(resp.Status(), resp.ApplicationproblemJSONDefault, resp.Body)
			}
			if err := saveConfig(env, cliConfig{Server: r.server, Token: resp.JSON200.Token, InsecureSkipTLSVerify: r.insecure}); err != nil {
				return err
			}
			fmt.Fprintf(env.Stdout, "Logged in to %s as %s (%s) until %s.\n", r.server, resp.JSON200.User.Username,
				resp.JSON200.User.Role, fmtTime(&resp.JSON200.ExpiresAt))
			return nil
		},
	}
}

func logoutCmd() *Command {
	var cf clientFlags
	return &Command{
		Name:  "logout",
		Short: "End the saved session",
		Flags: cf.register,
		Run: func(ctx context.Context, env *Env, _ []string) error {
			cfg, err := loadConfig(env)
			if err != nil {
				return err
			}
			if cfg.Token != "" {
				if c, err := cf.newClient(env); err == nil {
					_, _ = c.LogoutWithResponse(ctx) // best effort; forget it locally anyway
				}
			}
			cfg.Token = ""
			if err := saveConfig(env, cfg); err != nil {
				return err
			}
			fmt.Fprintln(env.Stdout, "Logged out.")
			return nil
		},
	}
}

func whoamiCmd() *Command {
	var (
		cf  clientFlags
		out outputFlag
	)
	return &Command{
		Name:  "whoami",
		Short: "Show the logged-in user",
		Flags: func(fs *flag.FlagSet) { cf.register(fs); out.register(fs) },
		Run: func(ctx context.Context, env *Env, _ []string) error {
			if err := out.validate(); err != nil {
				return err
			}
			c, err := cf.newClient(env)
			if err != nil {
				return err
			}
			resp, err := c.WhoamiWithResponse(ctx)
			if err != nil {
				return err
			}
			if resp.JSON200 == nil {
				return apiError(resp.Status(), resp.ApplicationproblemJSONDefault, resp.Body)
			}
			return out.print(env.Stdout, resp.JSON200, func(tw *tabwriter.Writer) {
				fmt.Fprintf(tw, "%s\t%s\n", resp.JSON200.Username, resp.JSON200.Role)
			})
		},
	}
}

// resourceCmd builds "VERB RESOURCE" subcommands that share client and
// output flags.
func resourceCmd(name, short, usage string, extra func(fs *flag.FlagSet), run func(ctx context.Context, env *Env, c *client.ClientWithResponses, out *outputFlag, args []string) error) *Command {
	var (
		cf  clientFlags
		out outputFlag
	)
	return &Command{
		Name:  name,
		Short: short,
		Usage: usage,
		Flags: func(fs *flag.FlagSet) {
			cf.register(fs)
			out.register(fs)
			if extra != nil {
				extra(fs)
			}
		},
		Run: func(ctx context.Context, env *Env, args []string) error {
			if err := out.validate(); err != nil {
				return err
			}
			c, err := cf.newClient(env)
			if err != nil {
				return err
			}
			return run(ctx, env, c, &out, args)
		},
	}
}

func exactArgs(args []string, n int, what string) error {
	if len(args) != n {
		return usageErrorf("expected %s, got %d argument(s)", what, len(args))
	}
	return nil
}

func printUsers(env *Env, out *outputFlag, v any, users []client.User) error {
	return out.print(env.Stdout, v, func(tw *tabwriter.Writer) {
		fmt.Fprintln(tw, "USERNAME\tROLE\tDEVICES\tDISABLED\tCREATED\tLAST LOGIN")
		for _, u := range users {
			scopes := "<none>"
			switch {
			case u.Role == client.Admin || (u.AllDevices != nil && *u.AllDevices):
				scopes = "<all>"
			case u.Scopes != nil && len(*u.Scopes) > 0:
				scopes = "scopes " + strings.Join(*u.Scopes, ",")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%v\t%s\t%s\n", u.Username, u.Role, scopes, u.Disabled, fmtTime(&u.CreatedAt), fmtTime(u.LastLoginAt))
		}
	})
}

func getUsersCmd() *Command {
	return withAliases(resourceCmd("users", "List users, or show one", "[NAME]", nil,
		func(ctx context.Context, env *Env, c *client.ClientWithResponses, out *outputFlag, args []string) error {
			if len(args) == 1 {
				resp, err := c.GetUserWithResponse(ctx, args[0])
				if err != nil {
					return err
				}
				if resp.JSON200 == nil {
					return apiError(resp.Status(), resp.ApplicationproblemJSONDefault, resp.Body)
				}
				return printUsers(env, out, resp.JSON200, []client.User{*resp.JSON200})
			}
			resp, err := c.ListUsersWithResponse(ctx)
			if err != nil {
				return err
			}
			if resp.JSON200 == nil {
				return apiError(resp.Status(), resp.ApplicationproblemJSONDefault, resp.Body)
			}
			return printUsers(env, out, resp.JSON200, resp.JSON200.Items)
		}), "user")
}

func withAliases(c *Command, aliases ...string) *Command {
	c.Aliases = aliases
	return c
}

func getTokensCmd() *Command {
	return withAliases(resourceCmd("tokens", "List your API tokens", "", nil,
		func(ctx context.Context, env *Env, c *client.ClientWithResponses, out *outputFlag, _ []string) error {
			resp, err := c.ListTokensWithResponse(ctx)
			if err != nil {
				return err
			}
			if resp.JSON200 == nil {
				return apiError(resp.Status(), resp.ApplicationproblemJSONDefault, resp.Body)
			}
			return out.print(env.Stdout, resp.JSON200, func(tw *tabwriter.Writer) {
				fmt.Fprintln(tw, "ID\tNAME\tPREFIX\tCREATED\tEXPIRES\tLAST USED")
				for _, t := range resp.JSON200.Items {
					fmt.Fprintf(tw, "%s\t%s\t%s…\t%s\t%s\t%s\n", t.Id, t.Name, t.Prefix, fmtTime(&t.CreatedAt), fmtTime(t.ExpiresAt), fmtTime(t.LastUsedAt))
				}
			})
		}), "token")
}

func createUserCmd() *Command {
	var role, scopes string
	var fromStdin, allDevices bool
	return resourceCmd("user", "Create a local user; viewers and operators see no devices until given --scopes or --all-devices",
		"NAME --role viewer|operator|admin [--scopes S1,S2 | --all-devices] [--password-stdin]",
		func(fs *flag.FlagSet) {
			fs.StringVar(&role, "role", "viewer", "viewer, operator or admin")
			fs.StringVar(&scopes, "scopes", "", "let the user see the devices of these scopes, comma-separated")
			fs.BoolVar(&allDevices, "all-devices", false, "let the user see every device")
			fs.BoolVar(&fromStdin, "password-stdin", false, "read the password from stdin")
		},
		func(ctx context.Context, env *Env, c *client.ClientWithResponses, out *outputFlag, args []string) error {
			if err := exactArgs(args, 1, "a username"); err != nil {
				return err
			}
			pw, err := readSecret(env, "Password for "+args[0], fromStdin)
			if err != nil {
				return err
			}
			if allDevices && scopes != "" {
				return usageErrorf("use --scopes or --all-devices, not both")
			}
			body := client.UserCreate{Username: args[0], Password: pw, Role: client.Role(role)}
			if scopes != "" {
				list := splitList(scopes)
				body.Scopes = &list
			}
			if allDevices {
				body.AllDevices = &allDevices
			}
			resp, err := c.CreateUserWithResponse(ctx, body)
			if err != nil {
				return err
			}
			if resp.JSON201 == nil {
				return apiError(resp.Status(), resp.ApplicationproblemJSONDefault, resp.Body)
			}
			return printUsers(env, out, resp.JSON201, []client.User{*resp.JSON201})
		})
}

func createTokenCmd() *Command {
	var days int
	return resourceCmd("token", "Create an API token; the secret is printed once", "NAME [--expires-in-days N]",
		func(fs *flag.FlagSet) {
			fs.IntVar(&days, "expires-in-days", 0, "days until the token expires (default never)")
		},
		func(ctx context.Context, env *Env, c *client.ClientWithResponses, out *outputFlag, args []string) error {
			if err := exactArgs(args, 1, "a token name"); err != nil {
				return err
			}
			body := client.TokenCreate{Name: args[0]}
			if days != 0 {
				body.ExpiresInDays = &days
			}
			resp, err := c.CreateTokenWithResponse(ctx, body)
			if err != nil {
				return err
			}
			if resp.JSON201 == nil {
				return apiError(resp.Status(), resp.ApplicationproblemJSONDefault, resp.Body)
			}
			return out.print(env.Stdout, resp.JSON201, func(tw *tabwriter.Writer) {
				fmt.Fprintf(tw, "%s\n", resp.JSON201.Token)
				fmt.Fprintf(env.Stderr, "Token %q created (id %s). Store it now; it is not shown again.\n", resp.JSON201.Name, resp.JSON201.Id)
			})
		})
}

func deleteCmdFor(name, short, what string, del func(ctx context.Context, c *client.ClientWithResponses, id string) (int, string, *client.Problem, []byte, error)) *Command {
	return resourceCmd(name, short, strings.ToUpper(what), nil,
		func(ctx context.Context, env *Env, c *client.ClientWithResponses, _ *outputFlag, args []string) error {
			if err := exactArgs(args, 1, "a "+what); err != nil {
				return err
			}
			code, status, problem, body, err := del(ctx, c, args[0])
			if err != nil {
				return err
			}
			if code != http.StatusNoContent {
				return apiError(status, problem, body)
			}
			fmt.Fprintf(env.Stdout, "%s %q deleted\n", name, args[0])
			return nil
		})
}

func deleteUserCmd() *Command {
	return deleteCmdFor("user", "Delete a user and their tokens", "name",
		func(ctx context.Context, c *client.ClientWithResponses, id string) (int, string, *client.Problem, []byte, error) {
			r, err := c.DeleteUserWithResponse(ctx, id)
			if err != nil {
				return 0, "", nil, nil, err
			}
			return r.StatusCode(), r.Status(), r.ApplicationproblemJSONDefault, r.Body, nil
		})
}

func deleteTokenCmd() *Command {
	return deleteCmdFor("token", "Revoke one of your API tokens", "id",
		func(ctx context.Context, c *client.ClientWithResponses, id string) (int, string, *client.Problem, []byte, error) {
			r, err := c.DeleteTokenWithResponse(ctx, id)
			if err != nil {
				return 0, "", nil, nil, err
			}
			return r.StatusCode(), r.Status(), r.ApplicationproblemJSONDefault, r.Body, nil
		})
}

func getCmd() *Command {
	sub := []*Command{getUsersCmd(), getTokensCmd(), getRunsCmd(), getVersionsCmd(), getCollectorsCmd()}
	for _, r := range resources {
		sub = append(sub, genericGetCmd(r))
	}
	return &Command{Name: "get", Short: "List or show resources", Sub: sub}
}

func createCmd() *Command {
	return &Command{Name: "create", Short: "Create a resource", Sub: []*Command{
		createUserCmd(), createTokenCmd(), createDeviceCmd(), createCredentialCmd(),
		createAccessProfileCmd(), createScopeCmd(), createBackupGroupCmd(), createOutputGroupCmd(), createJoinTokenCmd(),
	}}
}

func deleteCmd() *Command {
	sub := []*Command{deleteUserCmd(), deleteTokenCmd(), deleteCollectorCmd()}
	for _, r := range resources {
		if r.kind != "" {
			sub = append(sub, genericDeleteCmd(r))
		}
	}
	return &Command{Name: "delete", Short: "Delete a resource", Sub: sub}
}

func setCmd() *Command {
	return &Command{Name: "set", Short: "Change settings of an existing resource", Sub: []*Command{setUserCmd()}}
}

func setUserCmd() *Command {
	var role, scopes, disabled string
	var allDevices, noDevices bool
	return resourceCmd("user", "Change a user's role, devices or disabled state (admin)",
		"NAME [--role ROLE] [--scopes S1,S2 | --all-devices | --no-devices] [--disabled true|false]",
		func(fs *flag.FlagSet) {
			fs.StringVar(&role, "role", "", "viewer, operator or admin")
			fs.StringVar(&scopes, "scopes", "", "let the user see only the devices of these scopes, comma-separated; replaces the current access")
			fs.BoolVar(&allDevices, "all-devices", false, "let the user see every device")
			fs.BoolVar(&noDevices, "no-devices", false, "take away every device from the user")
			fs.StringVar(&disabled, "disabled", "", "true to block logins, false to allow them")
		},
		func(ctx context.Context, env *Env, c *client.ClientWithResponses, out *outputFlag, args []string) error {
			if err := exactArgs(args, 1, "a username"); err != nil {
				return err
			}
			var body client.UserUpdate
			if role != "" {
				r := client.Role(role)
				body.Role = &r
			}
			n := 0
			for _, set := range []bool{allDevices, noDevices, scopes != ""} {
				if set {
					n++
				}
			}
			switch {
			case n > 1:
				return usageErrorf("use only one of --scopes, --all-devices and --no-devices")
			case allDevices:
				body.AllDevices = &allDevices
			case noDevices:
				body.Scopes = &[]string{}
			case scopes != "":
				list := splitList(scopes)
				body.Scopes = &list
			}
			switch disabled {
			case "":
			case "true", "false":
				d := disabled == "true"
				body.Disabled = &d
			default:
				return usageErrorf("--disabled takes true or false, got %q", disabled)
			}
			if body == (client.UserUpdate{}) {
				return usageErrorf("nothing to change; give --role, --scopes, --all-devices, --no-devices or --disabled")
			}
			resp, err := c.UpdateUserWithResponse(ctx, args[0], body)
			if err != nil {
				return err
			}
			if resp.JSON200 == nil {
				return apiError(resp.Status(), resp.ApplicationproblemJSONDefault, resp.Body)
			}
			return printUsers(env, out, resp.JSON200, []client.User{*resp.JSON200})
		})
}
