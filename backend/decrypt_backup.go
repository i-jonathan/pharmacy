package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"pharmacy/config"
	"pharmacy/internal/backup"

	"golang.org/x/term"
)

// runDecryptBackup is the `decrypt-backup` command: it turns an encrypted backup copy
// (pharmacy-<date>.dump.age) back into a plain backup for pg_restore, and returns the process
// exit code. It tries BACKUP_PASSWORD from the built-in settings first, then asks: a copy made
// before the password was changed still opens with the old one. `age -d` does the same job, so a
// restore never depends on this binary.
func runDecryptBackup(args []string) int {
	var passwords []func() (string, error)
	if config.Conf.BackupPassword != "" {
		passwords = append(passwords, func() (string, error) {
			return config.Conf.BackupPassword, nil
		})
	}
	passwords = append(passwords, func() (string, error) {
		stdin := int(os.Stdin.Fd())
		if !term.IsTerminal(stdin) {
			return "", errors.New("no terminal to type the password in")
		}
		fmt.Fprint(os.Stderr, "Backup password: ")
		password, err := term.ReadPassword(stdin)
		fmt.Fprintln(os.Stderr)
		return string(password), err
	})
	stdout := os.Stdout
	return decryptBackup(args, stdout, term.IsTerminal(int(stdout.Fd())), os.Stderr, passwords...)
}

func decryptBackup(
	args []string, stdout io.Writer, stdoutIsTerminal bool, stderr io.Writer,
	passwords ...func() (string, error),
) int {
	flags := flag.NewFlagSet("decrypt-backup", flag.ContinueOnError)
	flags.SetOutput(stderr)
	output := flags.String(
		"o", "", "write the plain backup to this file instead of standard output",
	)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: decrypt-backup [-o OUTPUT] FILE.dump.age")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	if *output == "" && stdoutIsTerminal {
		fmt.Fprintln(stderr, "decrypt-backup: the backup isn't text: write it to a file with "+
			"-o FILE, or pipe it into pg_restore")
		return 2
	}

	if _, err := os.Stat(flags.Arg(0)); err != nil {
		fmt.Fprintln(stderr, "decrypt-backup:", err)
		return 1
	}

	dst, finish := stdout, func(ok bool) error { return nil }
	if *output != "" {
		temp := *output + ".partial"
		f, err := os.OpenFile(temp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			fmt.Fprintln(stderr, "decrypt-backup:", err)
			return 1
		}
		dst = f
		finish = func(ok bool) error {
			err := f.Close()
			if !ok || err != nil {
				os.Remove(temp)
				return err
			}
			return os.Rename(temp, *output)
		}
	}
	// A wrong password fails on the file's header, before anything is written, so the next
	// password can write to the same place.
	err := backup.ErrWrongPassword
	for i, password := range passwords {
		pw, perr := password()
		if perr != nil {
			err = perr
			break
		}
		if err = decryptFile(dst, flags.Arg(0), pw); !errors.Is(err, backup.ErrWrongPassword) {
			break
		}
		if i < len(passwords)-1 {
			fmt.Fprintln(stderr, "decrypt-backup: the built-in backup password doesn't open "+
				"this copy (it may be from before the password changed)")
		}
	}
	if err != nil {
		finish(false)
		fmt.Fprintln(stderr, "decrypt-backup:", err)
		return 1
	}
	if err := finish(true); err != nil {
		fmt.Fprintln(stderr, "decrypt-backup:", err)
		return 1
	}
	return 0
}

func decryptFile(dst io.Writer, path, password string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	return backup.Decrypt(dst, in, password)
}
