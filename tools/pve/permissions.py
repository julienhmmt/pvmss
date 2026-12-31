#!/usr/bin/env python3
"""Limit the PVMSS service account to the storages, networks and VMs it needs.

Run as root on a Proxmox VE 9 node. Prints a plan by default and changes nothing;
add --apply to run it. Safe to run again, for example to protect new VMs.
Needs only the Python standard library. See the in-app page /docs/proxmox-permissions.
"""

import argparse
import json
import os
import re
import shlex
import subprocess
import sys

VM = (
    "VM.Allocate VM.Audit VM.Clone VM.Config.CDROM VM.Config.CPU VM.Config.Cloudinit "
    "VM.Config.Disk VM.Config.HWType VM.Config.Memory VM.Config.Network VM.Config.Options "
    "VM.Console VM.GuestAgent.Audit VM.Migrate VM.PowerMgmt VM.Snapshot VM.Snapshot.Rollback"
)
ROLES = {
    "PVMSS_Audit": "Sys.Audit VM.Audit VM.GuestAgent.Audit Datastore.Audit Pool.Audit SDN.Audit",
    "PVMSS_VM": VM,
    # Holds every PVMSSUser privilege: Proxmox only lets the account grant what it has.
    "PVMSS_Pool": VM + " Pool.Allocate Pool.Audit Datastore.Audit Datastore.AllocateSpace SDN.Audit SDN.Use",
    "PVMSS_Storage": "Datastore.Audit Datastore.AllocateSpace",
    "PVMSS_Image": "Datastore.Audit Datastore.AllocateSpace Datastore.AllocateTemplate",
    "PVMSS_Network": "SDN.Audit SDN.Use",
    "PVMSS_Identity": "Sys.Audit User.Modify Realm.AllocateUser",
    "PVMSS_Node": "Sys.Audit Sys.AccessNetwork",
}
# Granted by PVMSS to each self-service user on their pool. Never rewritten here.
USER_ROLE = "PVMSSUser"
USER_PRIVS = (
    "VM.Allocate VM.Audit VM.Console VM.Config.Disk VM.Config.Network VM.Config.CPU "
    "VM.Config.Memory VM.Config.Options VM.Config.Cloudinit VM.Config.CDROM VM.PowerMgmt "
    "VM.Snapshot VM.Snapshot.Rollback Datastore.AllocateSpace Datastore.Audit SDN.Use"
)
BROAD_ROLE = "PVMSS_Service"
READ_ONLY = "PVMSS_Audit"
MANAGED_TAG = "pvmss"
MANAGED_POOL_PREFIX = "pvmss-"
NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]*")
POOL = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9._-]*){0,2}")
NETWORK = re.compile(r"[A-Za-z0-9]+(/[A-Za-z0-9]+)?")
USER = re.compile(r"[^\s:/@!]+@[A-Za-z][A-Za-z0-9._-]+")


class PermissionsError(Exception):
    """A problem to show to the operator without a traceback."""


def read(*command):
    """Return the JSON printed by a read-only Proxmox command."""
    try:
        done = subprocess.run(
            [*command, "--output-format", "json"], check=True, capture_output=True, text=True
        )
        return json.loads(done.stdout)
    except FileNotFoundError as error:
        raise PermissionsError(f"{command[0]} not found; run this on a Proxmox VE node") from error
    except subprocess.CalledProcessError as error:
        raise PermissionsError(f"{shlex.join(command)}: {error.stderr.strip()}") from error
    except json.JSONDecodeError as error:
        raise PermissionsError(f"{shlex.join(command)}: unexpected output") from error


def matching(pattern, what):
    def check(value):
        if not pattern.fullmatch(value):
            raise argparse.ArgumentTypeError(f"invalid {what}: {value!r}")
        return value

    return check


def parse_args(argv):
    name = matching(NAME, "name")
    pool = matching(POOL, "pool")
    parser = argparse.ArgumentParser(
        prog="permissions.py",
        description="Limit the PVMSS service account to what it needs. Prints a plan unless --apply is given.",
        epilog="Options marked (repeat) can be given several times.",
    )
    parser.add_argument("--storage", action="append", required=True, type=name, help="storage for VM disks or ISO images (repeat)")
    parser.add_argument("--image-storage", action="append", default=[], type=name, help="storage where PVMSS may also download cloud images (repeat)")
    parser.add_argument("--network", action="append", type=matching(NETWORK, "network"), help="SDN zone or zone/vnet (repeat, default: localnetwork, the local bridges)")
    parser.add_argument("--realm", action="append", type=name, help="realm where PVMSS creates accounts (repeat, default: pve)")
    parser.add_argument("--protect-vm", action="append", default=[], type=int, metavar="VMID", help="VM or container PVMSS must not change (repeat)")
    parser.add_argument("--protect-pool", action="append", default=[], type=pool, metavar="POOL", help="pool PVMSS must not change, with its members (repeat)")
    parser.add_argument("--protect-existing", action="store_true", help="protect every current guest without the pvmss tag, except templates")
    parser.add_argument("--user", default="pvmss-svc@pve", type=matching(USER, "user"), help="service account (default: %(default)s)")
    parser.add_argument("--token", default="pvmss-service-token", type=name, help="API token name (default: %(default)s)")
    parser.add_argument("--apply", action="store_true", help="make the changes")
    args = parser.parse_args(argv)
    if args.user == "root@pam":
        parser.error("root@pam cannot be limited; use a dedicated account")
    args.network = args.network or ["localnetwork"]
    args.realm = args.realm or ["pve"]
    return args


def load_state(user):
    users = {entry["userid"] for entry in read("pveum", "user", "list")}
    return {
        "roles": {r["roleid"]: set(filter(None, r.get("privs", "").split(","))) for r in read("pveum", "role", "list")},
        "user": user in users,
        "tokens": {t["tokenid"]: str(t.get("privsep", 1)) == "1" for t in read("pveum", "user", "token", "list", user)} if user in users else {},
        "acls": read("pveum", "acl", "list"),
        "guests": read("pvesh", "get", "/cluster/resources", "--type", "vm"),
        "storages": {s["storage"] for s in read("pvesh", "get", "/storage")},
        "pools": {p["poolid"] for p in read("pvesh", "get", "/pools")},
        "realms": {d["realm"] for d in read("pvesh", "get", "/access/domains")},
        "nodes": sorted(n["node"] for n in read("pvesh", "get", "/nodes")),
    }


def check_names(args, state):
    """A typo must stop the run: it could leave a VM unprotected."""
    wanted = [
        ("storage", {*args.storage, *args.image_storage}, state["storages"]),
        ("realm", set(args.realm), state["realms"]),
        ("pool", set(args.protect_pool), state["pools"]),
        ("VM", set(args.protect_vm), {int(g["vmid"]) for g in state["guests"]}),
    ]
    for what, names, known in wanted:
        missing = sorted(names - known)
        if missing:
            raise PermissionsError(f"unknown {what}: {', '.join(map(str, missing))}")
    owned = [p for p in args.protect_pool if p.startswith(MANAGED_POOL_PREFIX)]
    if owned:
        raise PermissionsError(f"pool managed by PVMSS, cannot be protected: {', '.join(owned)}")


def in_pool(guest, pool):
    current = guest.get("pool") or ""
    return current == pool or current.startswith(pool + "/")


def is_foreign(guest):
    tags = re.split(r"[;, ]+", guest.get("tags") or "")
    return MANAGED_TAG not in tags and str(guest.get("template", 0)) != "1"


def protected_paths(args, guests):
    chosen = [
        g for g in guests
        if int(g["vmid"]) in args.protect_vm
        or any(in_pool(g, p) for p in args.protect_pool)
        or (args.protect_existing and is_foreign(g))
    ]
    # Proxmox adds the rights of a pool to those of its guests, so both need the read-only role.
    pools = {*args.protect_pool, *(g["pool"] for g in chosen if g.get("pool"))}
    owned = sorted(p for p in pools if p.startswith(MANAGED_POOL_PREFIX))
    if owned:
        ids = ", ".join(str(g["vmid"]) for g in chosen if g.get("pool") in owned)
        raise PermissionsError(f"cannot protect {ids}: member of a pool managed by PVMSS ({', '.join(owned)})")
    return [f"/pool/{p}" for p in sorted(pools)] + [f"/vms/{i}" for i in sorted(int(g["vmid"]) for g in chosen)]


def wanted_acls(args, state):
    """Map each path to its role. The root path comes last, so the account never loses access midway."""
    images = dict.fromkeys(args.image_storage)
    acls = {path: READ_ONLY for path in protected_paths(args, state["guests"])}
    acls |= {"/vms": "PVMSS_VM", "/pool": "PVMSS_Pool", "/access/groups": "PVMSS_Identity"}
    acls |= {f"/access/realm/{realm}": "PVMSS_Identity" for realm in args.realm}
    acls |= {f"/sdn/zones/{network}": "PVMSS_Network" for network in args.network}
    acls |= {f"/storage/{s}": "PVMSS_Image" if s in images else "PVMSS_Storage" for s in [*args.storage, *images]}
    acls |= {f"/nodes/{node}": "PVMSS_Node" for node in state["nodes"]} if images else {}
    return acls | {"/": READ_ONLY}


def role_commands(roles):
    commands = []
    for role, privs in ROLES.items():
        if role not in roles:
            commands.append(["pveum", "role", "add", role, "--privs", privs])
        elif roles[role] != set(privs.split()):
            commands.append(["pveum", "role", "modify", role, "--privs", privs])
    if USER_ROLE not in roles:
        commands.append(["pveum", "role", "add", USER_ROLE, "--privs", USER_PRIVS])
    return commands


def is_protection(path, role):
    return role == READ_ONLY and path.startswith(("/vms/", "/pool/"))


def acl_commands(subject, kind, wanted, acls):
    """Add what is missing, then remove what is no longer wanted. Old protections always stay."""
    option = f"--{kind}s"
    current = {
        (a["path"], a["roleid"]): str(a.get("propagate", 1)) == "1"
        for a in acls if a["type"] == kind and a["ugid"] == subject
    }
    add = [
        ["pveum", "acl", "modify", path, option, subject, "--roles", role, "--propagate", "1"]
        for path, role in wanted.items() if not current.get((path, role))
    ]
    remove = [
        ["pveum", "acl", "delete", path, option, subject, "--roles", role]
        for path, role in current
        if (role in ROLES or role == BROAD_ROLE) and wanted.get(path) != role and not is_protection(path, role)
    ]
    return add + remove


def other_acls(subject, acls):
    known = {*ROLES, BROAD_ROLE}
    return [f"{a['roleid']} on {a['path']}" for a in acls if a["ugid"] == subject and a["roleid"] not in known]


def build_plan(args, state):
    token = f"{args.user}!{args.token}"
    wanted = wanted_acls(args, state)
    commands = role_commands(state["roles"])
    if not state["user"]:
        commands.append(["pveum", "user", "add", args.user, "--comment", "PVMSS service account", "--enable", "1"])
    commands += acl_commands(args.user, "user", wanted, state["acls"])
    if args.token not in state["tokens"]:
        commands.append(["pveum", "user", "token", "add", args.user, args.token, "--privsep", "0"])
    elif state["tokens"][args.token]:
        # Privilege separation: the token only has the rights granted to both it and the account.
        commands += acl_commands(token, "token", wanted, state["acls"])
    return commands, wanted


def written_paths(user, wanted):
    """Return the read-only paths where the account can still write, for example through a group."""
    allowed = set(ROLES[READ_ONLY].split())
    failures = []
    for path in (p for p, role in wanted.items() if role == READ_ONLY):
        granted = read("pveum", "user", "permissions", user, "--path", path).get(path, {})
        extra = sorted(set(granted) - allowed)
        if extra:
            failures.append(f"{path}: {', '.join(extra)}")
    return failures


def run(args):
    state = load_state(args.user)
    check_names(args, state)
    commands, wanted = build_plan(args, state)
    for command in commands:
        print(f"+ {shlex.join(command)}", flush=True)
        if args.apply:
            # The output is shown as is: Proxmox prints the secret of a new token only once.
            subprocess.run(command, check=True)
    protected = [path for path, role in wanted.items() if is_protection(path, role)]
    print(f"\nProtected: {', '.join(protected) or 'nothing'}")
    for note in other_acls(args.user, state["acls"]):
        print(f"Left unchanged: {note}")
    if not commands:
        print("Nothing to change.")
    elif not args.apply:
        print("Plan only, nothing was changed. Run again with --apply.")
        return
    failures = written_paths(args.user, wanted) if state["user"] or args.apply else []
    if failures:
        raise PermissionsError("the account can still write on:\n  " + "\n  ".join(failures))
    print("Checked: the account can only read the protected paths.")


def main(argv=None):
    args = parse_args(argv)
    if args.apply and os.geteuid() != 0:
        print("error: run as root on a Proxmox VE node", file=sys.stderr)
        return 1
    try:
        run(args)
    except PermissionsError as error:
        print(f"error: {error}", file=sys.stderr)
        return 1
    except subprocess.CalledProcessError as error:
        print(f"error: {shlex.join(error.cmd)} failed; fix it and run again", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
