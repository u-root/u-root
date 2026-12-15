// Copyright 2015-2017 the u-root Authors. All rights reserved
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// pty support. We used to import github.com/kr/pty but what we need is not that complex.
// Thanks to keith rarick for these functions.

func ptsopen() (controlPTY, processTTY *os.File, ttyname string, err error) {
	p, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, "", err
	}
	defer func() {
		if err != nil {
			_ = p.Close()
		}
	}()

	ttyname, err = ptsname(p)
	if err != nil {
		return nil, nil, "", err
	}

	err = ptsunlock(p)
	if err != nil {
		return nil, nil, "", err
	}

	v("OpenFile %v %x\n", ttyname, os.O_RDWR|syscall.O_NOCTTY)
	t, err := os.OpenFile(ttyname, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, "", err
	}
	return p, t, ttyname, nil
}

func ptsname(f *os.File) (string, error) {
	n, err := unix.IoctlGetInt(int(f.Fd()), unix.TIOCGPTN)
	if err != nil {
		return "", err
	}
	return "/dev/pts/" + strconv.Itoa(n), nil
}

func ptsunlock(f *os.File) error {
	// use TIOCSPTLCK with a zero valued arg to clear the pty lock
	return unix.IoctlSetPointerInt(int(f.Fd()), unix.TIOCSPTLCK, 0)
}

// setupCgroup creates a per-container cgroup v2 under cgpath, attaches pid to
// pflask.<pid>/cgroup.procs, and (unless groups is ".") enables the
// comma-separated controllers in cgroup.subtree_control. Whenever a new
// directory is created (on both success and error), its path is returned for
// removal after pid exits; preexisting directories return "".
func setupCgroup(cgpath, groups string, pid int, mkdir func(string, os.FileMode) error) (createdDir string, err error) {
	if cgpath == "" {
		return "", errors.New("empty cgroup path")
	}
	controllers, err := os.ReadFile(filepath.Join(cgpath, "cgroup.controllers"))
	if err != nil {
		return "", fmt.Errorf("cgroup v2 required at %q: %w", cgpath, err)
	}
	enable, err := subtreeControlEnable(cgpath, groups, controllers)
	if err != nil {
		return "", err
	}

	// Attach pid before writing cgroup.subtree_control: this empties a
	// non-root cgpath holding only pid and ensures any other internal
	// process triggers EBUSY even for threaded controllers.
	dir := filepath.Join(cgpath, fmt.Sprintf("pflask.%d", pid))
	createdDir = dir
	if err := mkdir(dir, 0o755); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
		createdDir = ""
	}

	if err := writeCgroupFile(filepath.Join(dir, "cgroup.procs"), strconv.Itoa(pid)); err != nil {
		return createdDir, err
	}
	if enable != "" {
		if err := writeCgroupFile(filepath.Join(cgpath, "cgroup.subtree_control"), enable); err != nil {
			return createdDir, err
		}
	}
	return createdDir, nil
}

func subtreeControlEnable(cgpath, groups string, controllers []byte) (string, error) {
	if groups == "." {
		return "", nil
	}
	scData, err := os.ReadFile(filepath.Join(cgpath, "cgroup.subtree_control"))
	if err != nil {
		return "", err
	}
	available := strings.Fields(string(controllers))
	enabled := strings.Fields(string(scData))
	var enable []string
	for g := range strings.SplitSeq(groups, ",") {
		if !slices.Contains(available, g) {
			return "", fmt.Errorf("cgroup v2 controller %q not available in %q (have %v)", g, cgpath, available)
		}
		tok := "+" + g
		if !slices.Contains(enabled, g) && !slices.Contains(enable, tok) {
			enable = append(enable, tok)
		}
	}
	return strings.Join(enable, " "), nil
}

// writeCgroupFile writes s to an existing cgroupfs file without O_CREATE.
func writeCgroupFile(path, s string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(s)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

type mount struct {
	src, dst, mtype, opts string
	flags                 uintptr
	dir                   bool
	needPrivilege         bool
}

// Add adds a mount to the global mountlist. Don't know if we need it, but we might for additional volumes?
func Add(src, dst, mtype, opts string, flags uintptr, dir bool) {
	mounts = append(mounts, mount{src: src, dst: dst, mtype: mtype, flags: flags, opts: opts, dir: dir})
}

// One mounts one mountpoint, using base as a prefix for the destination.
// If anything goes wrong, we just bail out; we've privatized the namespace
// so there is no cleanup we need to do.
func (m *mount) One(base string) error {
	dst := filepath.Join(base, m.dst)
	if m.dir {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return fmt.Errorf("mkdirall %v: %w", m.dst, err)
		}
	}
	if err := syscall.Mount(m.src, dst, m.mtype, m.flags, m.opts); err != nil {
		return fmt.Errorf("mount :%s: on :%s: type :%s: flags %x: opts :%v: %w",
			m.src, m.dst, m.mtype, m.flags, m.opts, err)
	}
	return nil
}

// MountAll mounts all the mount points. root is a bit special in that it just
// sets needed flags for non-shared mounts.
func MountAll(base string, unprivileged bool) error {
	if err := root.One(""); err != nil {
		return err
	}
	for _, m := range mounts {
		if m.needPrivilege && unprivileged {
			continue
		}
		if err := m.One(base); err != nil {
			return err
		}
	}
	return nil
}

// modedev returns a mode and dev suitable for use in mknod.
// It's very odd, but the Dev either needs to be byteswapped
// or comes back byteswapped. I just love it that the world
// has fixed on a 45-year-old ABI (stat in this case)
// that was abandoned by its designers 30 years ago.
// Oh well.
func modedev(st os.FileInfo) (uint32, int) {
	// Weird. The Dev is byte-swapped for some reason.
	dev := int(st.Sys().(*syscall.Stat_t).Dev)
	devlo := dev & 0xff
	dev >>= 8
	dev |= (devlo << 8)
	return uint32(st.Sys().(*syscall.Stat_t).Mode), dev
}

// makeConsole sets the right modes for the real console, then creates
// a /dev/console in the chroot.
func makeConsole(base, console string, unprivileged bool) error {
	if err := os.Chmod(console, 0o600); err != nil {
		log.Printf("%v", err)
	}
	if err := os.Chown(console, 0, 0); err != nil {
		log.Printf("%v", err)
	}

	st, err := os.Stat(console)
	if err != nil {
		return err
	}

	nn := filepath.Join(base, "/dev/console")
	mode, dev := modedev(st)
	if unprivileged {
		// In unprivileged uses, we can't mknod /dev/console, however,
		// we can just create a file /dev/console and use bind mount on file.
		if _, err := os.Stat(nn); err != nil {
			os.WriteFile(nn, []byte{}, 0o600) // best effort, ignore error
		}
	} else {
		if err := syscall.Mknod(nn, mode, dev); err != nil {
			log.Printf("%v", err)
		}
	}

	// if any previous steps failed, this one will too, so we can bail here.
	if err := syscall.Mount(console, nn, "", syscall.MS_BIND, ""); err != nil {
		return fmt.Errorf("mount :%s: on :%s: flags %v: %w",
			console, nn, syscall.MS_BIND, err)
	}
	return nil
}

// copyNodes makes copies of needed nodes in the chroot.
func copyNodes(base string) {
	nodes := []string{
		"/dev/tty",
		"/dev/full",
		"/dev/null",
		"/dev/zero",
		"/dev/random",
		"/dev/urandom",
	}

	for _, n := range nodes {
		st, err := os.Stat(n)
		if err != nil {
			log.Printf("%v", err)
		}
		nn := filepath.Join(base, n)
		mode, dev := modedev(st)
		if err := syscall.Mknod(nn, mode, dev); err != nil {
			log.Printf("%v", err)
		}
	}
}

// makePtmx creates /dev/ptmx in the root. Because of order of operations
// it has to happen at a different time than copyNodes.
func makePtmx(base string) {
	dst := filepath.Join(base, "/dev/ptmx")

	if _, err := os.Stat(dst); err == nil {
		return
	}

	if err := os.Symlink("/dev/pts/ptmx", dst); err != nil {
		log.Printf("%v", err)
	}
}

// makeSymlinks sets up standard symlinks as found in /dev.
func makeSymlinks(base string) {
	linkit := []struct {
		src, dst string
	}{
		{"/dev/pts/ptmx", "/dev/ptmx"},
		{"/proc/kcore", "/dev/core"},
		{"/proc/self/fd", "/dev/fd"},
		{"/proc/self/fd/0", "/dev/stdin"},
		{"/proc/self/fd/1", "/dev/stdout"},
		{"/proc/self/fd/2", "/dev/stderr"},
	}

	for i := range linkit {
		dst := filepath.Join(base, linkit[i].dst)

		if _, err := os.Stat(dst); err == nil {
			continue
		}

		if err := os.Symlink(linkit[i].src, dst); err != nil {
			log.Printf("%v", err)
		}
	}
}

var (
	cgpath  = flag.String("cgpath", "/sys/fs/cgroup", "cgroup v2 path")
	cgroup  = flag.String("cgroup", "", "comma-separated cgroup v2 controllers (or . for grouping only)")
	chroot  = flag.String("chroot", "", "where to chroot to")
	chdir   = flag.String("chdir", "/", "where to chrdir to in the chroot")
	keepenv = flag.Bool("keepenv", false, "Keep the environment")
	debug   = flag.Bool("d", false, "Enable debug logs")
	env     = flag.String("env", "", "other environment variables")
	user    = flag.String("user", "root" /*user.User.Username*/, "User name")
	root    = &mount{"", "/", "", "", syscall.MS_SLAVE | syscall.MS_REC, false, false}
	mounts  = []mount{
		{"proc", "/proc", "proc", "", syscall.MS_NOSUID | syscall.MS_NOEXEC | syscall.MS_NODEV, true, false},
		{"/proc/sys", "/proc/sys", "", "", syscall.MS_BIND, true, true},
		{"", "/proc/sys", "", "", syscall.MS_BIND | syscall.MS_RDONLY | syscall.MS_REMOUNT, true, true},
		{"sysfs", "/sys", "sysfs", "", syscall.MS_NOSUID | syscall.MS_NOEXEC | syscall.MS_NODEV | syscall.MS_RDONLY, true, true},
		{"tmpfs", "/dev", "tmpfs", "mode=755", syscall.MS_NOSUID | syscall.MS_STRICTATIME, true, true}, // unprivileged system needs a pre-populated /dev
		{"devpts", "/dev/pts", "devpts", "newinstance,ptmxmode=0660,mode=0620", syscall.MS_NOSUID | syscall.MS_NOEXEC, true, false},
		{"tmpfs", "/dev/shm", "tmpfs", "mode=1777", syscall.MS_NOSUID | syscall.MS_STRICTATIME | syscall.MS_NODEV, true, false},
		{"tmpfs", "/run", "tmpfs", "mode=755", syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_STRICTATIME, true, false},
	}
	v = func(string, ...any) {}

	errNoArgs   = errors.New("pflask: no args given")
	errNoChroot = errors.New("you are required to set the chroot via -chroot")
)

func main() {
	flag.Parse()
	if err := run(os.Args, flag.Args()); err != nil {
		log.Fatal(err)
	}
}

func run(osArgs, flagArgs []string) error {
	if *debug {
		v = log.Printf
	}
	v("pflask: Let's go!")

	if len(flagArgs) < 1 || len(osArgs) < 1 {
		return errNoArgs
	}

	// note the unshare system call worketh not for Go.
	// So do it ourselves. We have to start ourselves up again,
	// after having spawned ourselves with lots of clone
	// flags sets. To know that we spawned ourselves we add '#'
	// as the last arg. # was chosen because shells normally filter
	// it out, so its presence as our last arg is highly indicative
	// that we really spawned us. Also, for testing, you can always
	// pass it by hand to see what the namespace looks like.
	if !strings.HasPrefix(osArgs[len(osArgs)-1], "#") {
		a := append(slices.Clone(osArgs), "#")
		euid := syscall.Geteuid()
		v("Running as user %v\n", euid)
		if euid != 0 {
			a[len(a)-1] = "#u"
		}
		if *debug {
			testc := exec.Command("/bbin/echo", "    ===== cmd test")
			testc.Stdout = os.Stdout
			testc.Run()
			testc = exec.Command("/bbin/ls", a[0])
			testc.Stdout = os.Stdout
			testc.SysProcAttr = &syscall.SysProcAttr{Cloneflags: 0}
			testc.SysProcAttr.Cloneflags |= syscall.CLONE_NEWNS
			testc.SysProcAttr.Cloneflags |= syscall.CLONE_NEWUTS
			testc.SysProcAttr.Cloneflags |= syscall.CLONE_NEWIPC
			testc.SysProcAttr.Cloneflags |= syscall.CLONE_NEWPID
			if err := testc.Run(); err != nil {
				log.Printf("Could not run:\n   %v\n    %v\n", testc, err.Error())
			}
		}
		// spawn ourselves with the right unsharing settings.
		c := exec.Command(a[0], a[1:]...)
		c.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS | syscall.CLONE_NEWUTS | syscall.CLONE_NEWIPC | syscall.CLONE_NEWPID}
		c.SysProcAttr.Cloneflags |= syscall.CLONE_NEWNET

		if euid != 0 {
			c.SysProcAttr.Cloneflags |= syscall.CLONE_NEWUSER
			c.SysProcAttr.UidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: syscall.Getuid(), Size: 1}}
			c.SysProcAttr.GidMappings = []syscall.SysProcIDMap{{ContainerID: 0, HostID: syscall.Getgid(), Size: 1}}
		}
		c.Stdin = os.Stdin
		c.Stdout = os.Stdout
		c.Stderr = os.Stderr
		v("pflask: respawning...")
		if err := c.Run(); err != nil {
			if strings.Contains(err.Error(), "invalid argument") {
				log.Println("Ensure that your kernel is configured for CGROUPs and NS.")
				log.Println("The following are needed: IPC, PID, USER, UTS")
			}
			if strings.Contains(err.Error(), "device or resource busy") {
				log.Println("No clue...")
			}
			return fmt.Errorf("could not run %v: %w", c, err)
		}
		return nil
	}

	unprivileged := osArgs[len(osArgs)-1] == "#u"

	// unlike the original pflask, we require that you set a chroot.
	// If you make it /, strange things are bound to happen.
	// if that is too limiting we'll have to change this.
	if *chroot == "" {
		return errNoChroot
	}
	if *chroot == "/" {
		log.Println("[WARN]: chroot set to /: strange things are bound to happen")
	}

	v("greetings %v\n", flagArgs)
	a := flagArgs[:len(flagArgs)-1]
	if len(a) == 0 {
		return errNoArgs
	}

	v("pflask: ptsopen")
	controlPTY, processTTY, sname, err := ptsopen()
	if err != nil {
		return err
	}
	defer controlPTY.Close()
	defer processTTY.Close()

	// child code. Not really. What really happens here is we set
	// ourselves into the container, and spawn the child. It's a bit odd
	// but we're the parent, but we'll run in the container? I don't know
	// how else to do it. This may require we set some things up first,
	// esp. the network. But, it's all fun and games until someone loses
	// an eye.
	v("MountAll")
	if err := MountAll(*chroot, unprivileged); err != nil {
		return err
	}

	if !unprivileged {
		v("copyNodes")
		copyNodes(*chroot)
	}

	v("makePtmx")
	makePtmx(*chroot)

	v("makeSymlinks")
	makeSymlinks(*chroot)

	v("makeConsole")
	if err := makeConsole(*chroot, sname, unprivileged); err != nil {
		return err
	}

	// umask(0022);
	/* TODO: drop capabilities */
	// do_user(user);

	e := make(map[string]string)
	if *keepenv {
		for _, v := range os.Environ() {
			k := strings.SplitN(v, "=", 2)
			e[k[0]] = k[1]
		}
	}

	term := os.Getenv("TERM")
	e["TERM"] = term
	e["PATH"] = "/usr/sbin:/usr/bin:/sbin:/bin"
	e["USER"] = *user
	e["LOGNAME"] = *user
	e["HOME"] = "/root"

	if *env != "" {
		for c := range strings.SplitSeq(*env, ",") {
			k := strings.SplitN(c, "=", 2)
			if len(k) != 2 {
				log.Printf("Bogus environment string %v", c)
				continue
			}
			e[k[0]] = k[1]
		}
	}
	e["container"] = "pflask"

	if *cgroup == "" {
		var envs []string
		for k, v := range e {
			envs = append(envs, k+"="+v)
		}
		v("envs\n  %v\n", e)
		v("-- chroot --")
		if err := syscall.Chroot(*chroot); err != nil {
			return err
		}
		v("--- chdir --")
		if err := syscall.Chdir(*chdir); err != nil {
			return err
		}
		v("---- exec --")
		return syscall.Exec(a[0], a[1:], envs)
	}

	v("exec.Command")
	c := exec.Command(a[0], a[1:]...)
	c.Env = nil
	for k, v := range e {
		c.Env = append(c.Env, k+"="+v)
	}

	c.SysProcAttr = &syscall.SysProcAttr{
		Chroot:  *chroot,
		Setctty: true,
		Setsid:  true,
		Ptrace:  true,
	}
	c.Stdout = processTTY
	c.Stdin = processTTY
	c.Stderr = c.Stdout
	c.Dir = *chdir

	cgroupDir, err := startCgroupChild(c)
	if err != nil {
		return err
	}
	if cgroupDir != "" {
		defer os.Remove(cgroupDir)
	}
	// Close the parent's slave PTY FD so controlPTY sees EIO/EOF when the
	// child exits.
	_ = processTTY.Close()

	go io.Copy(controlPTY, os.Stdin)
	if _, err := io.Copy(os.Stdout, ptyReader{controlPTY}); err != nil {
		_ = c.Process.Kill()
		_ = c.Wait()
		return err
	}
	return c.Wait()
}

// startCgroupChild starts the ptraced container process, attaches it to the
// requested cgroup v2, detaches ptrace, and switches stdout to raw mode. On
// error after Start, it kills and reaps the child and removes any cgroup
// directory created by setupCgroup.
func startCgroupChild(c *exec.Cmd) (_ string, err error) {
	if err := c.Start(); err != nil {
		return "", err
	}

	var cgroupDir string
	defer func() {
		if err != nil {
			_ = c.Process.Kill()
			_ = c.Wait()
			if cgroupDir != "" {
				_ = os.Remove(cgroupDir)
			}
		}
	}()

	kid := c.Process.Pid
	log.Printf("Started %d\n", kid)

	// set up the containers, then resume the process.
	// Its children will get the containers as it clones.
	cgroupDir, err = setupCgroup(*cgpath, *cgroup, kid, os.Mkdir)
	if err != nil {
		return "", err
	}

	// sometimes the detach fails. Looks like a race condition: we're
	// sending the detach before the child has hit the TRACE_ME point.
	// Experimentally, when it fails, even one seconds it too short to
	// sleep. Sleep for 5 seconds.
	// Oh well it's not that. It's that there is some one of these
	// processes not in the PID namespace of the child? Who knows, sigh.
	// This is an aspect of the Go runtime that is seriously broken.
	const maxDetachAttempts = 100
	for i := range maxDetachAttempts {
		if err = syscall.PtraceDetach(kid); err == nil {
			break
		}
		if i+1 < maxDetachAttempts {
			log.Printf("Could not detach %v, sleeping 250 milliseconds", kid)
			time.Sleep(250 * time.Millisecond)
		}
	}
	if err != nil {
		return "", fmt.Errorf("could not detach %d after %d attempts: %w", kid, maxDetachAttempts, err)
	}

	if err = raw(); err != nil {
		return "", err
	}
	return cgroupDir, nil
}

// ptyReader turns Linux's EIO on reading a PTY master after all slave FDs
// close into io.EOF without masking EIO from writing to os.Stdout.
type ptyReader struct{ r io.Reader }

func (p ptyReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if errors.Is(err, syscall.EIO) {
		return n, io.EOF
	}
	return n, err
}
