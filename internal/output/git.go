package output

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// localBranch is the branch Netrove commits to in its own repositories.
const localBranch = "main"

// openRepo opens the bare repository at path, creating it if needed.
// Repositories are bare, like Oxidized's, so nothing else is on disk.
func openRepo(path string) (*git.Repository, error) {
	repo, err := git.PlainOpen(path)
	if errors.Is(err, git.ErrRepositoryNotExists) {
		return git.PlainInitWithOptions(path, &git.PlainInitOptions{
			Bare:        true,
			InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName(localBranch)},
		})
	}
	return repo, err
}

// commitFile writes content to file (slash-separated) on the local branch
// and commits it. It makes no commit when the file already has that
// content, which makes retried deliveries idempotent.
func commitFile(repo *git.Repository, file string, content []byte, message string, author object.Signature) (plumbing.Hash, bool, error) {
	branch := plumbing.NewBranchReferenceName(localBranch)
	var parent *object.Commit
	ref, err := repo.Reference(branch, true)
	switch {
	case err == nil:
		parent, err = repo.CommitObject(ref.Hash())
		if err != nil {
			return plumbing.ZeroHash, false, err
		}
	case errors.Is(err, plumbing.ErrReferenceNotFound):
	default:
		return plumbing.ZeroHash, false, err
	}

	blob, err := writeObject(repo.Storer, plumbing.BlobObject, func(w io.Writer) error {
		_, err := w.Write(content)
		return err
	})
	if err != nil {
		return plumbing.ZeroHash, false, err
	}
	var root *object.Tree
	if parent != nil {
		if root, err = parent.Tree(); err != nil {
			return plumbing.ZeroHash, false, err
		}
	}
	newRoot, err := putPath(repo.Storer, root, strings.Split(file, "/"), blob)
	if err != nil {
		return plumbing.ZeroHash, false, err
	}
	if root != nil && newRoot == root.Hash {
		return parent.Hash, false, nil
	}
	commit := &object.Commit{
		Author: author, Committer: author, Message: message, TreeHash: newRoot,
	}
	if parent != nil {
		commit.ParentHashes = []plumbing.Hash{parent.Hash}
	}
	hash, err := encodeObject(repo.Storer, commit)
	if err != nil {
		return plumbing.ZeroHash, false, err
	}
	if err := repo.Storer.SetReference(plumbing.NewHashReference(branch, hash)); err != nil {
		return plumbing.ZeroHash, false, err
	}
	return hash, true, nil
}

func writeObject(s storer.EncodedObjectStorer, t plumbing.ObjectType, fill func(io.Writer) error) (plumbing.Hash, error) {
	obj := s.NewEncodedObject()
	obj.SetType(t)
	w, err := obj.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if err := fill(w); err != nil {
		_ = w.Close()
		return plumbing.ZeroHash, err
	}
	if err := w.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	return s.SetEncodedObject(obj)
}

// putPath returns the hash of tree with parts set to blob, writing any new
// trees. tree may be nil for an empty tree.
func putPath(s storer.EncodedObjectStorer, tree *object.Tree, parts []string, blob plumbing.Hash) (plumbing.Hash, error) {
	var entries []object.TreeEntry
	if tree != nil {
		entries = append(entries, tree.Entries...)
	}
	name := parts[0]
	idx := -1
	for i, e := range entries {
		if e.Name == name {
			idx = i
			break
		}
	}
	var entry object.TreeEntry
	if len(parts) == 1 {
		entry = object.TreeEntry{Name: name, Mode: filemode.Regular, Hash: blob}
	} else {
		var sub *object.Tree
		if idx >= 0 && entries[idx].Mode == filemode.Dir {
			var err error
			if sub, err = object.GetTree(s, entries[idx].Hash); err != nil {
				return plumbing.ZeroHash, err
			}
		}
		h, err := putPath(s, sub, parts[1:], blob)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		entry = object.TreeEntry{Name: name, Mode: filemode.Dir, Hash: h}
	}
	if idx >= 0 {
		if entries[idx] == entry {
			return tree.Hash, nil
		}
		entries[idx] = entry
	} else {
		entries = append(entries, entry)
	}
	// Git orders tree entries by name, comparing directories as "name/".
	key := func(e object.TreeEntry) string {
		if e.Mode == filemode.Dir {
			return e.Name + "/"
		}
		return e.Name
	}
	sort.Slice(entries, func(i, j int) bool { return key(entries[i]) < key(entries[j]) })
	return encodeObject(s, &object.Tree{Entries: entries})
}

func encodeObject(s storer.EncodedObjectStorer, o interface {
	Encode(plumbing.EncodedObject) error
}) (plumbing.Hash, error) {
	obj := s.NewEncodedObject()
	if err := o.Encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	return s.SetEncodedObject(obj)
}

// readFile returns a file's content on the local branch, for tests and
// for checking what a repository holds.
func readFile(repo *git.Repository, file string) (string, error) {
	ref, err := repo.Reference(plumbing.NewBranchReferenceName(localBranch), true)
	if err != nil {
		return "", err
	}
	c, err := repo.CommitObject(ref.Hash())
	if err != nil {
		return "", err
	}
	f, err := c.File(file)
	if err != nil {
		return "", err
	}
	return f.Contents()
}

// push sends the local branch to the remote's branch. Up to date is not
// an error. A rejected push explains that someone else wrote to the branch.
func push(repo *git.Repository, url, remoteBranch string, auth transport.AuthMethod, timeout time.Duration) error {
	spec := config.RefSpec(fmt.Sprintf("refs/heads/%s:refs/heads/%s", localBranch, remoteBranch))
	// An anonymous remote keeps the URL out of the repository's config, so
	// changing it in the output group takes effect on the next push.
	remote := git.NewRemote(repo.Storer, &config.RemoteConfig{Name: "netrove", URLs: []string{url}})
	opts := &git.PushOptions{RemoteName: "netrove", RefSpecs: []config.RefSpec{spec}, Auth: auth}
	errc := make(chan error, 1)
	go func() { errc <- remote.Push(opts) }()
	var err error
	select {
	case err = <-errc:
	case <-time.After(timeout):
		return fmt.Errorf("push to %s timed out after %s", url, timeout)
	}
	switch {
	case err == nil, errors.Is(err, git.NoErrAlreadyUpToDate):
		return nil
	case errors.Is(err, git.ErrNonFastForwardUpdate) || strings.Contains(err.Error(), "non-fast-forward"):
		return fmt.Errorf("push to %s branch %s was rejected because the remote has commits Netrove does not; "+
			"Netrove must be the only writer of that branch: %w", url, remoteBranch, err)
	default:
		return fmt.Errorf("push to %s: %w", url, err)
	}
}
