package tapguard

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/cilium/ebpf"
	g "github.com/onsi/gomega"
	"golang.org/x/sys/unix"
)

// mountBPF mounts a bpffs for the test, or skips the test.
func mountBPF(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	if err := unix.Mount("bpf", dir, "bpf", 0, ""); err != nil {
		t.Skipf("mounting a bpffs: %v", err)
	}

	t.Cleanup(func() { _ = unix.Unmount(dir, unix.MNT_DETACH) })

	return dir
}

func pinnedGuest() GuestConfig {
	egress := EgressPolicy{
		Mode:  EgressAllowList,
		Allow: []EgressRule{{Prefix: netip.MustParsePrefix("10.0.0.1/32")}},
	}

	config := staticGuest(guestMAC, "10.0.0.5")
	config.Policy.Prefixes = prefixes("10.0.0.0/24")
	config.Egress = &egress

	return config
}

// TestTenant_withoutPinsDetachesOnClose is the contrast to the pinned case:
// without a PinRoot, the guest is not guarded after Close.
func TestTenant_withoutPinsDetachesOnClose(t *testing.T) {
	skipWithoutRoot(t)
	gt := g.NewWithT(t)

	enterNetns(t, newNetns(t))

	tap := createTap(t, "tp-u1")

	tenant, err := NewTenant(TenantConfig{Segment: "tenant-a"}, nil)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(tenant.AddGuest("u1", tap.ifindex, pinnedGuest())).To(g.Succeed())
	gt.Expect(attachedPrograms(t, tap.ifindex)).To(g.Equal(2))

	gt.Expect(tenant.Close()).To(g.Succeed())
	gt.Expect(attachedPrograms(t, tap.ifindex)).To(g.BeZero())
}

// TestTenant_pinnedGuestSurvivesRestart checks that a pinned guest stays
// guarded after the process closes all its handles, and that a new Tenant
// adopts the pinned state: the same programs stay attached, the counters
// and learned bindings are kept, and stale state is removed.
func TestTenant_pinnedGuestSurvivesRestart(t *testing.T) {
	skipWithoutRoot(t)
	gt := g.NewWithT(t)

	root := mountBPF(t)

	enterNetns(t, newNetns(t))

	tap := createTap(t, "tp-p1")
	config := TenantConfig{Segment: "tenant-a", PinRoot: root}

	first, err := NewTenant(config, nil)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(first.AddGuest("p1", tap.ifindex, pinnedGuest())).To(g.Succeed())

	// The guest claims an address, which the Binder learns.
	learned := netip.MustParseAddr("10.0.0.7")
	gt.Expect(first.Binder().HandleEvent(Event{
		Ifindex: tap.ifindex, Kind: EventClaim, MAC: guestMAC, Addr: learned,
	})).To(g.Succeed())

	// Stale state that the next process must remove: an address that the
	// policy does not allow, a routed prefix that it does not have, and an
	// egress rule that it does not have.
	guest := first.lookup(tap.ifindex)
	gt.Expect(guest.guard.Bind(tap.ifindex, netip.MustParseAddr("192.168.9.9"))).To(g.Succeed())
	gt.Expect(guest.guard.BindPrefix(tap.ifindex, netip.MustParsePrefix("10.99.0.0/16"))).To(g.Succeed())
	staleRule := ruleKey(tap.ifindex, netip.MustParsePrefix("203.0.113.0/24"))
	gt.Expect(guest.egress.objs.EgressRules.Update(staleRule, egressEgressRule{Action: uint8(actionAllow)},
		ebpf.UpdateAny)).To(g.Succeed())

	// The process goes away.
	gt.Expect(first.Close()).To(g.Succeed())
	gt.Expect(attachedPrograms(t, tap.ifindex)).To(g.Equal(2), "the pinned programs were detached")

	// Nothing holds a handle now. The pinned guard still drops an unbound
	// source and passes the learned address.
	tap.send(t, ipv4Frame(guestMAC, "10.0.0.6", "10.0.0.1", 17, udpPayload(1, 2)))
	tap.send(t, ipv4Frame(guestMAC, "10.0.0.7", "10.0.0.1", 17, udpPayload(1, 2)))

	// A new process adopts the pinned state.
	second := openTenant(t, config)
	gt.Expect(second.AddGuest("p1", tap.ifindex, pinnedGuest())).To(g.Succeed())
	gt.Expect(attachedPrograms(t, tap.ifindex)).To(g.Equal(2), "the guest was attached twice")

	gt.Eventually(func() Counters {
		counters, _ := second.Counters(tap.ifindex)

		return counters
	}).Should(g.SatisfyAll(g.HaveField("DropUnbound", uint64(1)), g.HaveField("Pass", uint64(1))))

	gt.Expect(second.Binder().Bindings(tap.ifindex)).To(g.ContainElement(g.SatisfyAll(
		g.HaveField("Addr", learned), g.HaveField("Static", false),
	)))

	guest = second.lookup(tap.ifindex)

	var value uint8

	gt.Expect(guest.guard.objs.Bindings.Lookup(bindingKey(tap.ifindex, netip.MustParseAddr("192.168.9.9")), &value)).
		To(g.MatchError(ebpf.ErrKeyNotExist), "a stale binding was kept")
	gt.Expect(guest.guard.routedPrefixes(tap.ifindex)).To(g.BeEmpty(), "a stale routed prefix was kept")

	// A lookup in a trie matches the longest prefix, so list the keys.
	rules, err := rulesOf(guest.egress.objs.EgressRules, tap.ifindex)
	gt.Expect(err).NotTo(g.HaveOccurred())
	gt.Expect(rules).NotTo(g.ContainElement(staleRule), "a stale egress rule was kept")
	gt.Expect(rules).To(g.HaveLen(3))

	// Removing the guest detaches it and removes its pins.
	gt.Expect(second.RemoveGuest(tap.ifindex)).To(g.Succeed())
	gt.Expect(attachedPrograms(t, tap.ifindex)).To(g.BeZero())

	_, err = os.Stat(filepath.Join(root, "tenant-a", "guests", "p1"))
	gt.Expect(err).To(g.MatchError(os.ErrNotExist))
}
