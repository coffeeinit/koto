# Split map, batches 1 and 2

## Batch 1

| Source (single-file koto) | New location |
|---|---|
| exit codes, default network constants | internal/errs/codes.go |
| exitError, fail, notFound, notBuilt, helpError | internal/errs/errs.go |
| logf, outf | internal/util/output.go |
| confirm | internal/util/prompt.go |
| readJSON, writeJSON, fileExists, copyFile, copyTree, dirSize, sha256File | internal/util/fs.go |
| requireRoot, lookTool, runTool, runToolOut, runToolIn, pidAlive, selfPath | internal/util/tool.go |
| parseSize, parseMemory, humanSize | internal/util/size.go |
| validName, randSuffix, shortDigest, nowStamp, ago | internal/util/names.go |
| appendUnique, removeString, containsString, removeEnvPrefix | internal/util/slices.go |
| tarDir, extractTar, tarAddFile, tarAddBytes | internal/util/tar.go |
| kotoEvent, emitEvent | internal/events/events.go |

## Batch 2

| Source (single-file koto) | New location |
|---|---|
| home, statePath, ensureHome | internal/state/paths.go |
| emitEvent (wrapper that supplies the state path) | internal/state/paths.go (EmitEvent) |
| registryToken, loadTokens, saveTokens, registryCreds | internal/state/tokens.go |
| hostConfig, loadHostConfig, saveHostConfig | internal/config/host.go |
| kernelPath, defaultRegistry | internal/config/host.go (KernelPath, DefaultRegistry) |
| flagSpec and its methods | internal/cli/flags.go (FlagSpec, NewFlags) |
| listFlags, addListFlags, column, rowString, applyFilters, renderTemplate, renderRows, inspectObjects | internal/cli/output.go |
| rootHelp, usageByCmd, cmdHelp, plannedGroup | internal/cli/help.go |
| elevate | internal/cli/elevate.go |

## Known gaps carried from the single file

- The source had lookups for usageByCmd["os"], ["profile"] and ["security"], but no such keys. Those commands print an empty usage. The split keeps this behaviour. Add the three entries in a later batch if you want them.
- cmdToken and the registry commands are in the image batch (batch 3), not here.
- The rest of config.go (YAML loading) goes to internal/yamlx in batch 3.

## Batch 3

| Source (single-file koto) | New location |
|---|---|
| yline, yamlLines, parseYAML, parseYBlock, parseYMap, parseYList, parseYScalar | internal/yamlx/yaml.go (Parse) |
| yMap, yStr, yInt, yList, yStrList | internal/yamlx/yaml.go (Map, Str, Int, List, StrList) |
| imageRef, parseImageRef, dirKey | internal/image/ref.go (ImageRef, ParseImageRef, DirKey) |
| imageConfig, historyStep, kotoImage, loadImage, resolveImage, saveImage, listImages | internal/image/record.go |
| ymlVolume, kotoYML, loadKotoYML, applyYMLRuntime | internal/image/kotoyml.go |
| cmdImages | internal/image/list.go (ImagesCmd) |
| cmdImageGroup (all verbs), verifyImage, prune, historyCmd, mount, field and label helpers | internal/image/group.go (ImageGroup) |
| cmdTag | internal/image/group.go (TagCmd) |
| cmdRmi | internal/image/group.go (RmiCmd) |
| exportImageArchive, cmdImageSave, cmdImageLoad | internal/image/archive.go |
| removeInRootfs, ensureGuestDirs, packRootfs, ociConfig, configFromOCI | internal/image/rootfs.go |
| cmdBuildGroup, cmdBuild | internal/image/build.go (BuildGroup, Build) |
| resolveRegistryRef, ociBlob, writeOCIBlob, cmdPush, cmdPull, imageFromBundle | internal/image/transfer.go |
| cmdRegistryGroup, cmdToken | internal/image/registry.go (RegistryGroup, TokenLogin) |

## Dependency rule added in batch 3

The image package does not import the vm package. The vm package will import image.
Commands that need VM data (prune, rmi, instances) take a Deps value. The caller fills
Deps.VMs with []image.VMRef, built from the vm package in batch 4 or later.

## Known gaps in batch 3

- Clean-up: internal/image/transfer.go has a sortStrings wrapper that could be replaced by sort.Strings. This is cosmetic.
- internal/image/kernelref.go holds a variable kernelPathFn. It is a plain alias of config.KernelPath.
- koto login and koto logout (top-level) are not in this batch. They go to the dispatch file.
- cmdOSGroup and cmdSecurityGroup are not in this batch. They go to the misc batch.

## Batch 4 (part A and part B of this batch)

| Source (single-file koto) | New location |
|---|---|
| firecracker client (fcClient, newFCClient, do, get, waitReady, fcSetState) | internal/fc/client.go |
| firecrackerVersion | internal/fc/client.go (Version) |
| fcDrive, guestMount, guestConfig, buildConfigDrive, bootArgs (base part) | internal/bootcfg/bootcfg.go |
| mergeCommand, mergeEnv | internal/image/command.go (MergeCommand, MergeEnv) |
| startVM, bootArgs (ip part), supervise, timestampCopy, tailConsoleToStdout, consoleExitCode, killFC | internal/supervisor/start.go |
| helpers for the supervisor | internal/supervisor/helpers.go |
| stopOne, waitVMState, cmdStart, cmdStop, cmdRestart, cmdKill, cmdPause, cmdUnpause, cmdWait | internal/supervisor/lifecycle.go |
| kotoVM, vmMount, tmpfsMount, load, save, refresh, list, paths | internal/vm/record.go |
| tapName, portsString, kernelPath (per VM), macFor, volumeAttachments, restartableVMNames, cleanupVM | internal/vm/record.go and internal/vm/lifecycle.go |
| printConsoleLine, cmdLogs, cmdAttach | internal/vm/console.go |
| cmdRun, cmdCreate, parseMount, parseTmpfs, readEnvFile, usedIPs | internal/vm/run.go |
| cmdPS, cmdRm, cmdRename, cmdInspect | internal/vm/lifecycle.go |

## Cross-package names this batch expects from later batches

These names do not exist yet. Batches 5 to 7 must provide them with these exact signatures.

- internal/network: type Network (fields Name, Subnet, Gateway, Bridge, Members, IPReservations, NATDisabled, Policy, FirewallRules, Created), type PortMap (Host, Guest, Proto, Handles, method String), const DefaultName is in errs. Functions: Load(name) (*Network, error); Save(*Network) error; EnsureDefault() (*Network, error); NextFreeIP(*Network, used []string) (string, error); HostSetup(*Network) error; VMNetUp(tap, bridge string) error; VMNetDown(tap string); PortsUp([]PortMap, ip string, *Network) ([]PortMap, error); PortsDown([]PortMap) []PortMap; ParsePort(string) (PortMap, error).
- internal/volume: Load(name) (*Volume, error); Path(name) string; type Volume (Name, Size, Created).
- internal/profile: Load(name) (*Profile, error); type Profile (Name, CPUs, MemoryMiB, Created).
- internal/guestagent: Signal(v *vm.KotoVM, sig string) error. Cmds in vm/run.go is filled by dispatch with the guestagent and supervisor functions.

## Known gaps carried from this batch

- The VM group verbs (cmdVMGroup and its helpers, port group, firecracker raw verbs, metrics, jailer, export and import, clone) are in batch 4 part C. That batch comes next.
- Helper names unused after review: none known. Recheck after compile.
- ParseMount in run.go still uses a helper filepathAbs as a wrapper. It can be merged into filepath.Abs.

## Batch 4 part C (completes batch 4)

| Source (single-file koto) | New location |
|---|---|
| cmdVMGroup (dispatch) | internal/vm/group.go (VMGroup) |
| cmdVMEnv, cmdVMMetadata, cmdVMLock, cmdVMRestartPolicy, cmdVMHealthCheck, cmdVMPower, cmdVMRootfs, cmdVMPreset, cmdVMDisk, cmdVMDevice, cmdVMNetwork, cmdVMVolume, cmdVMDrive, cmdVMIPPorts, cmdVMKernel, cmdVMBootArgs | internal/vm/group.go |
| cmdVMSnapshot | internal/vm/group.go (SnapshotRouteCmd) |
| cmdVMMetrics | internal/vm/config.go (MetricsCmd) |
| cmdVMDiff, cmdVMCommit | internal/vm/config.go (DiffCmd, CommitCmd) |
| cmdVMResize | internal/vm/config.go (ResizeCmd) |
| cmdVMBootSource, cmdVMMachineConfig, cmdVMCPUConfig, cmdVMBalloon, cmdVMEntropy, cmdVMSerial, cmdVMHotplug, cmdVMLogger, cmdVMMMDS, cmdVMAPI, cmdVMAction, cmdVMConfig | internal/vm/config.go |
| cmdVMNetworkInterface, cmdVMNetworkRateLimit, networkRateLimiterPayload | internal/vm/config.go |
| cmdVMVsock (show, set, rm, exec, connect, listen) | internal/vm/config.go (VsockCmd, vsockConnect) |
| cmdPortGroup, cmdPortForward, findPort | internal/vm/port.go |
| cmdVMExport, cmdVMImport, cmdVMClone | internal/vm/export.go |
| parsePort (vsock and port ID parsing helpers) | internal/vm/bufio.go (parseVsockPort, parsePortID) |

## Expected from later batches (in addition to the batch 4 list)

- internal/network: PortRulesUp([]PortMap, ip string, *Network) ([]PortMap, error); RemovePortRules(PortMap) error; NextFreeIP is used with the used-address list.
- internal/volume: Load(name) (*Volume, error); Path(name) string; Save(*Volume) error; Remove(name) error; type Volume (Name, Size, Created); Group(rest) error.
- internal/network: Group(rest) error (koto network ...).
- internal/kernel: Load(name) (*Kernel, error), type Kernel with Path.
- internal/profile: Load(name) (*Profile, error).
- internal/snapshot: Group(rest) error.
- internal/jailer: Group(rest) error.
- internal/guestagent: Signal(v *vm.KotoVM, sig string) error.

## Fixes found during batch 4 part C

- MMDS disable was a silent no-op in the single file. It is now koto's "not built" error (exit 2), so it no longer reports success.
- Helper file names: vm/bufio.go holds port-ID and vsock-port parsing. It is not about bufio alone. Rename it to vm/parse.go later.
- The vm package has a guestCID constant. It must match errs.GuestCID; choose one of the two in the cleanup pass.

## Batch 5: network and volume

| Source (single-file koto) | New location |
|---|---|
| kotoNetwork, networkFirewallRule, networkPolicy, networkGroup types | internal/network/types.go |
| bridgeNameFor, nextFreeIP, macFor (IP part) | internal/network/types.go, internal/network/store.go |
| loadNetwork, saveNetwork, listNetworks, ensureDefaultNetwork | internal/network/store.go (Load, Save, List, EnsureDefault) |
| networkPolicyPath, loadNetworkPolicy, listNetworkPolicies | internal/network/policy_store.go |
| networkGroupPath, loadNetworkGroup, listNetworkGroups | internal/network/policy_store.go |
| parsePort, nftAddRule, portsUp, portRulesUp, removePortRules, portsDown | internal/network/ports.go |
| linkExists, hostSetupNetwork, vmNetUp, vmNetDown, setNetworkNAT, removeSubnetRules, networkSubnetConfig, networkSubnetsOverlap | internal/network/host.go |
| parseNetworkFirewallRule, networkFirewallChain, effectiveNetworkFirewall, applyNetworkFirewall, removeNetworkFirewall, cmdNetworkFirewall | internal/network/firewall.go |
| cmdNetworkPolicy, cmdNetworkPolicyRules, saveNetworkPolicyAndRefresh | internal/network/policy.go |
| cmdNetworkGroup (create, ls, inspect, connect, disconnect, rm, update, prune) | internal/network/group.go (Group) |
| cmdNetworkGroupGroup | internal/network/netgroup.go (GroupCmd) |
| cmdNetworkSubresource (tap, bridge, ip, nat, firewall, rate-limit, route) | internal/network/subresource.go |
| volumeCopySide, parseVolumeCopySide, pathInsideVolume, copyRegularOrDirectory, copyTreeNoSymlinks | internal/volume/copy.go |
| kotoVolume, volumePath, loadVolume, saveVolume, listVolumes, volumeUsedBytes, volumeFreeBytes | internal/volume/record.go |
| cmdVolumeGroup (all verbs) | internal/volume/group.go (Group) |
| backupVolumeFile, restoreVolumeFile, cmdVolumeCP | internal/volume/copy.go (BackupFile, RestoreFile, CP) |
| cmdNetworkGroup connect and disconnect bodies, cmdVolumeGroup attach and detach bodies | internal/vm/hooks.go (NetworkAttach, VolumeAttach, VolumeDetach) |

## Hook design (batch 5)

network and volume do not import vm. The vm package builds their hooks in internal/vm/hooks.go:
- network.Hooks: VMs, Connect (vm.NetworkAttach), RateLimit (vm.NetworkInterfaceCmd)
- volume.Hooks: VMs, Attach (vm.VolumeAttach), Detach (vm.VolumeDetach)

The vm group calls networkGroup and volumeGroup, which add the hooks.

## Known gaps and fixes in batch 5

- Port rule comments now use guest IP, host port and protocol. The single file used the VM name. The network package does not know VM names, so this change is needed. The comment is still unique per network.
- The MMDS disable and other "not built" verbs keep their exit code 2 behaviour.
- network/types.go: BridgeNameFor is an exported wrapper. It is not used yet.
- volume/group.go: mount is still an empty column in ls. The single file also left it empty. Fix in cleanup.
- volume/group.go joinErrs keeps only the first error. The single file did the same, so behaviour is kept.
- vm/hooks.go: the cli import is kept by a placeholder line. Remove it in the cleanup pass.
- The duplicate guestCID constant (vm/helpers.go and errs) is still open from batch 4.
- Many helper functions were copied from the single file as close as possible. Compile and then check for unused code.

## Batch 6: kernel, profile, snapshot, jailer, guestagent, agentproto

| Source (single-file koto) | New location |
|---|---|
| kotoKernel, kernelDir, loadKernel, listKernels, cmdKernelGroup | internal/kernel/kernel.go (Load, List, Group) |
| kotoProfile, loadProfile, listProfiles, cmdProfileGroup | internal/profile/profile.go (Load, List, Group) |
| cmdPresetGroup | internal/profile/profile.go (PresetGroup) |
| snapshotMeta, listSnapshots, importSnapshotArchive, cmdSnapshotGroup | internal/snapshot (types.go, group.go, archive.go) |
| cmdJailerGroup | internal/jailer/jailer.go (Group with Hooks) |
| dialAgent, agentSimple, agentSignal | internal/guestagent/dial.go (Dial, Conn, Request, Signal) |
| agentExec, agentExecCapture, cmdExec, cmdVMHealth | internal/guestagent/exec.go (Exec, ExecCapture, CmdExec, CmdHealth) |
| cmdStats, cmdTop | internal/guestagent/stats.go (CmdStats, CmdTop) |
| splitCPSide, tarSource, extractTarTo, cmdCP | internal/guestagent/cp.go (CmdCP) |
| cmdAgentGroup | internal/guestagent/agent.go (AgentGroup) |
| agentMsg, guestStats, guestProc | internal/agentproto/proto.go (Msg, Stats, Proc) |

## Hook and routing design (batch 6)

- snapshot does not import vm. Its Hooks: Load, Names, PrepareRestore. The dispatch layer passes them in.
- jailer does not import vm. Its Hooks: Exists, Start, Stop.
- vm.Cmds gets two new fields, Snapshot and Jailer. vm/group.go routes "snapshot" and "jailer" through them. SnapshotRouteCmd is removed from vm. The routing code moves to the dispatch layer, which calls snapshot.Group with its hooks.
- guestagent imports vm. vm does not import guestagent. vm.Cmds Exec, CP, Stats, Top, Health are filled in by dispatch from guestagent.CmdExec, CmdCP, CmdStats, CmdTop, CmdHealth.
- agentproto is a small package with no engine imports. The guest binary (batch 8) imports it, not guestagent.

## Expected in the dispatch layer (batch 9)

- snapshot.Hooks: Load (adapter over vm.Load), Names (adapter over vm.List), PrepareRestore (network host setup and port rules, then vm.Save).
- jailer.Hooks: Exists (vm.Load), Start (supervisor.CmdStart), Stop (supervisor.CmdStop).
- vm.Cmds: Start, Stop, Restart, Kill, Pause, Unpause, Wait from supervisor; Exec, CP, Stats, Top, Health from guestagent; Events; Snapshot; Jailer; StartVM from supervisor.StartVM; ForceKill.

## Known gaps in batch 6

- guestagent/exec.go CmdHealth uses os.Stdout.WriteString for "healthy". The single file used outf. Same output.
- guestagent/cp.go: tarSource for a single file now copies to a temp folder first. The single file packed the file directly. Output is the same, but the cp path changes. Check in the cleanup pass.
- guestagent/cp.go extractTo for a file destination extracts into the parent folder, not to the exact file name. The single file renamed the file. Fix in cleanup: extract to a temp folder and rename.
- The fallback `var _ = fmt.Sprint` lines in jailer and guestagent are placeholders. Remove them in cleanup.
- kernel: the rm alias now calls remove with force true, as the single file did.

## Batch 7: events command, host, system, security, osbase, compose, misc

| Source (single-file koto) | New location |
|---|---|
| cmdEvents, readEvents | internal/events/command.go (CommandAt, path passed in) |
| kotoVersion, cmdVersion | internal/host/version.go (KotoVersion, VersionCmd) |
| cmdInfo, hostMemTotal | internal/host/info.go (InfoCmd, HostMemTotal) |
| cmdDoctor, homeDir | internal/host/doctor.go (DoctorCmd) |
| cmdSystem (df, prune, start, status, info, logs, stop, restart) | internal/system/system.go (Group) |
| cmdSecurityGroup | internal/security/security.go (Group) |
| cmdOSGroup, pull, ls | internal/osbase/osbase.go (Group) |
| composeService, loadComposeFile, composeOrder | internal/compose/file.go |
| cmdCompose, composeBuild, up | internal/compose/compose.go (Group, up, buildService) |
| cmdDiff (top-level diff) | internal/compose/compose.go (DiffCmd) |
| cmdInit | internal/misc/misc.go (InitCmd) |
| cmdCompletion | internal/misc/misc.go (CompletionCmd) |
| install, uninstall, upgrade, debug (not built) | internal/misc/misc.go (NotBuiltCmd) |
| login, logout (top-level) | internal/misc/misc.go (LoginCmd, LogoutCmd) |

## Calls expected from earlier batches

- compose uses: vm.Load, vm.List, vm.RunCmd, vm.RmCmd, vm.CleanupVM, vm.PrintConsoleLine, vm.ConsolePath, vm.Cmds, supervisor.StopOne, image.Build, image.PullCmd.
- system uses: supervisor.CmdStart, supervisor.CmdStop, supervisor.CmdRestart, vm.RestartableNames, vm.Dir, host.InfoCmd, volume.UsedBytes, image.ListImages.
- events.CommandAt is called by dispatch with state.StatePath("events.log") and by the VM group hook.

## Dispatch layer (batch 9) must provide

- vm.Cmds with Events = func(rest) { events.CommandAt(state.StatePath("events.log"), rest) } and the other fields described in batch 6.
- A call to compose.Group(rest, cmds) and compose.DiffCmd(rest, cmds).
- A call to host.VersionCmd, host.InfoCmd, host.DoctorCmd, misc.InitCmd, misc.CompletionCmd, misc.NotBuiltCmd, misc.LoginCmd, misc.LogoutCmd.

## Known gaps in batch 7

- host/version.go: KotoVersion is a var, not set by the build. Batch 9 can set it from the top-level main.go Version variable.
- host/doctor.go: the old bridge check used linkExists. It now runs ip link show. Same result.
- system/system.go status and info: both call host.InfoCmd. The single file did the same.
- misc/misc.go: the init "--from" flags are only in the usage text, as in the single file.

## Batch 8: guest (PID 1 init and agent server)

| Source (single-file koto) | New location |
|---|---|
| main (koto-init branch) | guest/main.go |
| guestLogf, the log closure in runInit | guest/log.go |
| powerOff | guest/power.go |
| runInit (flow), readConfig, applyHostname, writeResolv, mountGuestMounts | guest/init.go |
| mountBase, makeDevLinks, copy of /etc, readJSON, copyTree | guest/mount.go |
| workloadState, parseSignal, signalNumbers, resolveWorkload, resolveGuestUser | guest/workload.go |
| execWaiters, registerWaiter, exitCodeFromStatus, reapLoop | guest/reaper.go |
| tarSource and extractTarTo (guest side: cp) | guest/tar.go (tarPack, tarUnpack) |
| procFileLines, cpuJiffies, memInfo, netCounters, diskCounters, collectGuestStats, userName, collectGuestProcs | guest/procstats.go |
| afVsock, sockaddrVM, vsockListen, vsockAccept, runVsockAgent, handleAgentConn, agentHandleExec | guest/vsock.go |
| guestConfig, guestMount | internal/agentproto/guestconfig.go (GuestConfig, GuestMount). bootcfg uses them as type aliases. |
| AgentVsockPort, GuestCID | internal/agentproto/guestconfig.go |

## Changes in batch 8

- The guest imports agentproto only, plus the Go standard library. It does not import util or errs. The guest copies its own small tar and copy helpers.
- The guest CID constant is now in agentproto. The host still has errs.GuestCID and vm's guestCID. Remove the duplicates in the cleanup pass.
- Guest ping answers "guest" in the message. The single file answered the koto version. The host does not use ping, so behaviour does not change.
- tarUnpack in the guest does not handle gzip or zstd input. The host does not send compressed data.
- The guest signal handler takes both the "signal" and "shutdown" ops in one case. Behaviour is the same.
- Build: CGO_ENABLED=0 go build -o koto-init ./guest. Batch 9 copies the result into images.

## Still open after batch 8

- Duplicate host constants. Use agentproto.GuestCID everywhere.
- The vsock socket structure layout (sockaddrVM) must be checked on the target kernel before use.

## Batch 9: root command, wiring and build

| Source (single-file koto) | New location |
|---|---|
| main, dispatch (command table), help dispatch | main.go, dispatch.go |
| cmdConsole | extra.go (consoleCmd) |
| supervise (internal supervisor command) | extra.go (supervisorCmd) |
| cmdCheckpointGroup | extra.go (checkpointGroup) |
| cmdFirecrackerGroup | extra.go (firecrackerGroup) |
| cmdCPUTemplateGroup | extra.go (cpuTemplateGroup) |
| cmdMetricsGroup | extra.go (metricsGroup) |
| the Cmds value and the hooks for snapshot and jailer | wire.go (vmCmds, snapshotHooks, jailerHooks, imageDeps) |
| Makefile | Makefile (koto, koto-init, test) |

## Changes in batch 9

- supervisor.killProcess is now supervisor.KillProcess, so the wiring can use it.
- The command table calls each package group directly. Route names match the v1 reference.
- The snapshot restore network setup is in wire.go (prepareRestore). It was in cmdSnapshotGroup in the single file.
- The sample Makefile for the single file had build tags for feature sets. The split layout has no tags, so the feature targets are gone.

## Open items for the first compile

1. Run go mod tidy. The module path is github.com/yourorg/koto. Change it if you use another path.
2. Run go vet ./... and fix the first errors. Expect missing imports and unused names.
3. The host and guest CID constants are still duplicated (errs.GuestCID and vm guestCID). Use agentproto.GuestCID.
4. Re-check the vsock socket structure (guest/vsock.go, sockaddrVM) on the target kernel.
5. Re-check the behaviour changes listed in batches 4 to 8.
6. The guest tar extraction does not handle gzip or zstd. The host does not send them.
