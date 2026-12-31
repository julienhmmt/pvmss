#!/usr/bin/env python3
"""Tests for permissions.py. No Proxmox needed."""

import contextlib
import io
import pathlib
import re
import subprocess
import unittest
from unittest import mock

import permissions as p

ROOT = pathlib.Path(__file__).resolve().parents[2]
USER = "pvmss-svc@pve"
TOKEN = f"{USER}!pvmss-service-token"


def state(**changes):
    base = {
        "roles": {},
        "user": False,
        "tokens": {},
        "acls": [],
        "guests": [
            {"vmid": 100, "name": "nas", "tags": "prod", "pool": "infra"},
            {"vmid": 101, "name": "dns"},
            {"vmid": 200, "name": "alice", "tags": "pvmss;web", "pool": "pvmss-alice"},
            {"vmid": 900, "name": "debian", "template": 1},
            {"vmid": 102, "name": "db", "pool": "infra/db"},
        ],
        "storages": {"local", "vmdata"},
        "pools": {"infra", "infra/db", "pvmss-alice"},
        "realms": {"pam", "pve"},
        "nodes": ["pve1", "pve2"],
    }
    return {**base, **changes}


def installed(wanted, kind="user", subject=USER):
    return [{"path": path, "roleid": role, "type": kind, "ugid": subject, "propagate": 1} for path, role in wanted.items()]


def args(*extra):
    return p.parse_args(["--storage", "vmdata", *extra])


def plan(options, current):
    commands, wanted = p.build_plan(options, current)
    return [" ".join(c) for c in commands], wanted


class Plan(unittest.TestCase):
    def test_new_installation(self):
        commands, _ = plan(args(), state())
        self.assertIn("pveum role add PVMSSUser --privs " + p.USER_PRIVS, commands)
        self.assertTrue(any(c.startswith(f"pveum user add {USER}") for c in commands))
        self.assertTrue(commands[-1].startswith(f"pveum user token add {USER}"))
        acls = [c for c in commands if " acl " in c]
        self.assertIn(" / ", acls[-1])

    def test_no_role_grants_permissions_modify(self):
        self.assertNotIn("Permissions.Modify", " ".join(p.ROLES.values()))

    def test_second_run_changes_nothing(self):
        options = args("--protect-pool", "infra")
        wanted = p.wanted_acls(options, state())
        roles = {r: set(v.split()) for r, v in p.ROLES.items()} | {p.USER_ROLE: {"Custom"}}
        current = state(roles=roles, user=True, tokens={"pvmss-service-token": False}, acls=installed(wanted))
        self.assertEqual(plan(options, current)[0], [])

    def test_existing_installation_loses_broad_role_last(self):
        broad = installed({"/": p.BROAD_ROLE})
        commands, _ = plan(args(), state(user=True, tokens={"pvmss-service-token": False}, acls=broad))
        self.assertEqual(commands[-1], f"pveum acl delete / --users {USER} --roles {p.BROAD_ROLE}")

    def test_separated_token_gets_the_same_rights(self):
        commands, wanted = plan(args(), state(user=True, tokens={"pvmss-service-token": True}))
        self.assertEqual(sum(f"--tokens {TOKEN}" in c for c in commands), len(wanted))

    def test_removed_storage_loses_access_but_protections_stay(self):
        old = installed({"/storage/local": "PVMSS_Storage", "/vms/101": p.READ_ONLY, "/pool/infra": p.READ_ONLY, "/sdn": "Custom"})
        commands, _ = plan(args(), state(user=True, acls=old))
        self.assertEqual([c for c in commands if "acl delete" in c], [f"pveum acl delete /storage/local --users {USER} --roles PVMSS_Storage"])
        self.assertEqual(p.other_acls(USER, old), ["Custom on /sdn"])

    def test_non_propagated_acl_is_repaired(self):
        old = [{**a, "propagate": 0} for a in installed({"/vms": "PVMSS_VM"})]
        self.assertTrue(any("modify /vms " in c for c in plan(args(), state(user=True, acls=old))[0]))

    def test_image_storage_replaces_storage_role(self):
        _, wanted = plan(args("--image-storage", "vmdata"), state())
        self.assertEqual(wanted["/storage/vmdata"], "PVMSS_Image")
        self.assertEqual((wanted["/nodes/pve1"], wanted["/nodes/pve2"]), ("PVMSS_Node", "PVMSS_Node"))
        self.assertNotIn("/nodes/pve1", plan(args(), state())[1])


class Protection(unittest.TestCase):
    def test_pool_covers_members_and_nested_pools(self):
        self.assertEqual(p.protected_paths(args("--protect-pool", "infra"), state()["guests"]), ["/pool/infra", "/pool/infra/db", "/vms/100", "/vms/102"])

    def test_vm_also_protects_its_pool(self):
        self.assertEqual(p.protected_paths(args("--protect-vm", "100"), state()["guests"]), ["/pool/infra", "/vms/100"])

    def test_existing_skips_pvmss_guests_and_templates(self):
        paths = p.protected_paths(args("--protect-existing"), state()["guests"])
        self.assertEqual(paths, ["/pool/infra", "/pool/infra/db", "/vms/100", "/vms/101", "/vms/102"])

    def test_similar_tag_is_not_a_pvmss_guest(self):
        self.assertTrue(p.is_foreign({"tags": "pvmss-old"}))

    def test_guest_in_a_pvmss_pool_is_refused(self):
        with self.assertRaisesRegex(p.PermissionsError, "200"):
            p.protected_paths(args("--protect-vm", "200"), state()["guests"])

    def test_unknown_names_are_refused(self):
        for extra in (["--protect-vm", "999"], ["--protect-pool", "nope"], ["--storage", "nope"], ["--realm", "nope"], ["--protect-pool", "pvmss-alice"]):
            with self.subTest(extra), self.assertRaises(p.PermissionsError):
                p.check_names(args(*extra), state())


class Run(unittest.TestCase):
    def go(self, *extra, permissions=None, current=None):
        out, err = io.StringIO(), io.StringIO()
        with (
            mock.patch.object(p, "load_state", return_value=current or state()),
            mock.patch.object(p, "read", side_effect=lambda *c: {c[-1]: permissions or {"VM.Audit": 1}}),
            mock.patch.object(p.os, "geteuid", return_value=0),
            mock.patch.object(p.subprocess, "run") as run,
            contextlib.redirect_stdout(out),
            contextlib.redirect_stderr(err),
        ):
            code = p.main(["--storage", "vmdata", *extra])
        return code, run, out.getvalue(), err.getvalue()

    def test_plan_runs_nothing(self):
        code, run, out, _ = self.go()
        self.assertEqual(code, 0)
        run.assert_not_called()
        self.assertIn("nothing was changed", out)

    def test_apply_runs_every_command(self):
        code, run, out, _ = self.go("--apply")
        self.assertEqual(code, 0)
        self.assertEqual(run.call_count, out.count("+ pveum"))

    def test_remaining_write_access_fails(self):
        code, _, _, err = self.go("--apply", "--protect-vm", "101", permissions={"VM.Audit": 1, "VM.PowerMgmt": 1})
        self.assertEqual(code, 1)
        self.assertIn("/vms/101: VM.PowerMgmt", err)

    def test_failed_command_stops(self):
        with (
            mock.patch.object(p, "load_state", return_value=state()),
            mock.patch.object(p.os, "geteuid", return_value=0),
            mock.patch.object(p.subprocess, "run", side_effect=subprocess.CalledProcessError(1, ["pveum", "x"])) as run,
            contextlib.redirect_stdout(io.StringIO()),
            contextlib.redirect_stderr(io.StringIO()),
        ):
            self.assertEqual(p.main(["--storage", "vmdata", "--apply"]), 1)
        self.assertEqual(run.call_count, 1)

    def test_apply_needs_root(self):
        with mock.patch.object(p.os, "geteuid", return_value=1000), contextlib.redirect_stderr(io.StringIO()):
            self.assertEqual(p.main(["--storage", "vmdata", "--apply"]), 1)

    def test_bad_input_is_refused(self):
        for bad in (["--user", "root@pam"], ["--user", "nobody"], ["--storage", "a b"], ["--storage=-x"], ["--network", "a/b/c"], ["--protect-vm", "x"]):
            with self.subTest(bad), self.assertRaises(SystemExit), contextlib.redirect_stderr(io.StringIO()):
                p.parse_args(["--storage", "vmdata", *bad])

    def test_missing_pveum_is_explained(self):
        with mock.patch.object(p.subprocess, "run", side_effect=FileNotFoundError), self.assertRaisesRegex(p.PermissionsError, "Proxmox VE node"):
            p.read("pveum", "role", "list")


class InSync(unittest.TestCase):
    """The same roles are written in the documentation and in the server."""

    def test_documentation(self):
        expected = {**p.ROLES, p.USER_ROLE: p.USER_PRIVS}
        for lang in ("en", "fr"):
            text = (ROOT / f"server/internal/docs/seed/recovered/proxmox-permissions.{lang}.md").read_text()
            found = dict(re.findall(r'^pveum roleadd (\S+) -privs "([^"]+)"', text, re.M))
            for role, privs in expected.items():
                with self.subTest(lang=lang, role=role):
                    self.assertEqual(set(found[role].split()), set(privs.split()))

    def test_server_user_role(self):
        text = (ROOT / "server/internal/cluster/proxmox_pools.go").read_text()
        block = re.search(r"rolePrivileges = \[\]string\{(.*?)\n\}", text, re.S).group(1)
        self.assertEqual(set(re.findall(r'"([^"]+)"', block)), set(p.USER_PRIVS.split()))

    def test_pool_role_can_grant_the_user_role(self):
        self.assertLessEqual(set(p.USER_PRIVS.split()), set(p.ROLES["PVMSS_Pool"].split()))


if __name__ == "__main__":
    unittest.main()
