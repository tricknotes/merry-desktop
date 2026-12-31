// The Go side of the main window (internal/appservice/board.go).
import { call } from "../native";

export type Health = "ok" | "starting" | "warning" | "failed" | "done" | "stopped";
export type Action = "start" | "stop" | "restart";
export type Kind = "container" | "volume" | "network" | "image" | "buildCache";

export interface App {
  name: string;
  version: string;
  os: string;
  vm: boolean;
}
export interface Endpoint {
  id: string;
  name: string;
  address: string;
}
export interface Engine {
  connected: boolean;
  endpoint: Endpoint;
  version: string;
  os: string;
  cpus: number;
  memory: number;
  preferred: string;
  error: string;
}
export interface Port {
  ip: string;
  public: number;
  private: number;
  proto: string;
}
export interface Mount {
  type: string;
  name: string;
  source: string;
  target: string;
  readOnly: boolean;
}
export interface Container {
  id: string;
  name: string;
  project: string;
  service: string;
  image: string;
  imageId: string;
  state: string;
  status: string;
  health: Health;
  reason: string;
  unchecked: boolean;
  output: string;
  oneOff: boolean;
  exitCode: number;
  created: string;
  finished: string;
  restarts: number;
  ports: Port[];
  mounts: Mount[];
  networks: string[];
}
export interface Holder {
  id: string;
  name: string;
  /** "" outside Compose */
  project: string;
  service: string;
}
/** A port or a container name that something else has. */
export interface Conflict {
  port: number;
  proto: string;
  name: string;
  holder: Holder | null;
  outside: boolean;
}
export interface Service {
  name: string;
  health: Health;
  reason: string;
  /** It runs, but nothing is known about the program inside. */
  unchecked: boolean;
  /** The ports it usually listens on, if all are closed. */
  closedPorts: number[];
  conflict: Conflict | null;
  image: string;
  containers: Container[];
  /** In the Compose file, but without a container. */
  absent: boolean;
  dependsOn: { service: string; condition: string; missing: boolean }[];
  ports: Port[];
  volumes: Mount[];
  networks: string[];
  hostNetwork: boolean;
  affects: string[];
  blockedBy: string[];
}
export interface Folder {
  state: "exists" | "missing" | "unknown";
  repo: string;
  worktree: boolean;
  branch: string;
}
/** A project that another one is linked to (F-41). */
export interface Need {
  project: string;
  progress: "ready" | "waiting" | "trouble" | "broken";
  reason: string;
  /** They need each other; this link does not decide which starts first. */
  loop: boolean;
}
export interface Project {
  name: string;
  health: Health;
  services: Service[];
  dir: string;
  configFiles: string[];
  folder: Folder;
  volumes: string[];
  networks: string[];
  needs: Need[];
  neededBy: string[];
  lastUsed: string;
}
export interface Volume {
  name: string;
  short: string;
  project: string;
  driver: string;
  anonymous: boolean;
  created: string;
  usedBy: string[];
}
export interface Network {
  id: string;
  name: string;
  short: string;
  project: string;
  driver: string;
  builtIn: boolean;
  created: string;
  usedBy: string[];
  projects: string[];
}
export interface Image {
  id: string;
  tags: string[];
  project: string;
  size: number;
  created: string;
  usedBy: string[];
}
export interface Snapshot {
  projects: Project[];
  loose: Container[];
  volumes: Volume[];
  networks: Network[];
  bridges: Bridge[];
  images: Image[];
}
/** A container in the networks of several projects, such as a shared proxy. */
export interface Bridge {
  id: string;
  container: string;
  project: string;
  health: Health;
  status: string;
  projects: string[];
}
export interface Item {
  kind: Kind;
  id: string;
  name: string;
  size: number;
  detail: string;
  data: boolean;
  running: boolean;
}
export interface Group {
  title: string;
  project: string;
  detail: string;
  items: Item[];
  /** Not offered, because containers of others use them. */
  kept: { kind: Kind; name: string; usedBy: string[] }[] | null;
}
export interface Section {
  id: string;
  title: string;
  why: string;
  preselect: boolean;
  groups: Group[];
}
export interface Removal {
  kind: Kind;
  id: string;
  name: string;
  stop: boolean;
  gone: string;
}
export interface Removed {
  kind: Kind;
  id: string;
  name: string;
  error: string;
  freed: number;
}
export interface LogLine {
  time: string;
  container: string;
  stderr: boolean;
  text: string;
}

export type EnvState = "set" | "default" | "command" | "with" | "optional" | "missing" | "unused";
/** The variables of a project (internal/envs). Never holds a value. */
export interface EnvView {
  with: string;
  withSuggestions: string[];
  variables: { name: string; state: EnvState; services: string[]; required: boolean; buildOnly: boolean; later: boolean; command: string; suggestions: string[] }[];
  commands: string[];
}

/** The data of a project that can be saved (F-44). */
export interface DataVolume {
  name: string;
  short: string;
  services: string[];
  image: string;
}
export interface SavedSnapshot {
  id: string;
  name: string;
  created: string;
  project: string;
  dir: string;
  auto: boolean;
  size: number;
  volumes: { short: string; image: string; size: number }[];
  warnings: string[];
  usable: boolean;
}
export interface ProjectData {
  volumes: DataVolume[];
  others: Mount[];
  snapshots: SavedSnapshot[];
}

/** One entry of the build history (internal/builds). */
export interface Build {
  ref: string;
  service: string;
  name: string;
  status: "running" | "completed" | "failed" | "canceled";
  started: string;
  seconds: number;
  steps: number;
  cached: number;
  failure: {
    message: string;
    step: string;
    file: string;
    line: number;
    source: { line: number; text: string; failed: boolean }[];
    logs: string[];
  } | null;
}
export interface BuildStep {
  name: string;
  seconds: number;
  cached: boolean;
  error: string;
  log: string;
}

export const api = {
  app: () => call<App>("App"),
  language: () => call<{ current: string; chosen: string }>("Language"),
  setLanguage: (chosen: string) => call<void>("SetLanguage", chosen),
  engine: () => call<Engine>("Engine"),
  endpoints: () => call<Endpoint[]>("Endpoints"),
  selectEndpoint: (id: string) => call<Engine>("SelectEndpoint", id),
  overview: () => call<Snapshot>("Overview"),
  actOnProject: (project: string, services: string[], action: Action) =>
    call<void>("ActOnProject", project, services, action),
  actOnContainer: (id: string, action: Action) => call<void>("ActOnContainer", id, action),
  logs: (containers: string[], since: string, tail: number) =>
    call<LogLine[]>("ContainerLogs", { containers, since, tail }),
  usages: (ids: string[]) => call<Record<string, { cpuPercent: number; memoryBytes: number }>>("Usages", ids),
  volumeSizes: () => call<Record<string, number>>("VolumeSizes"),
  ownVM: () => call<{ setUp: boolean; status: string; sleeping: boolean }>("OwnVM"),
  startVM: () => call<void>("Start"),
  wakeVM: () => call<void>("WakeVM"),
  projectEnv: (project: string) => call<EnvView>("ProjectEnv", project),
  setEnvSource: (project: string, name: string, source: { command?: string; optional?: boolean }) =>
    call<{ ok: boolean; unknown: boolean; message: string }>("SetEnvSource", project, name, source),
  setEnvWith: (project: string, command: string) => call<void>("SetEnvWith", project, command),
  forgetPorts: (project: string, service: string) => call<void>("ForgetPorts", project, service),
  upProject: (project: string) => call<void>("UpProject", project),
  rebuildService: (project: string, service: string, freshVolumes: boolean) => call<void>("RebuildService", project, service, freshVolumes),
  /** The bytes of a shell are base64, as Go writes []byte. */
  openShell: (container: string, user: string, cols: number, rows: number) => call<string>("OpenShell", container, user, cols, rows),
  readShell: (id: string) => call<{ data: string; ended: boolean; exitCode: number; error: string }>("ReadShell", id),
  writeShell: (id: string, data: string) => call<void>("WriteShell", id, data),
  resizeShell: (id: string, cols: number, rows: number) => call<void>("ResizeShell", id, cols, rows),
  closeShell: (id: string) => call<void>("CloseShell", id),
  projectData: (project: string) => call<ProjectData>("ProjectData", project),
  saveSnapshot: (project: string, name: string, volumes: string[]) => call<void>("SaveSnapshot", project, name, volumes),
  restoreSnapshot: (project: string, id: string) => call<void>("RestoreSnapshot", project, id),
  removeSnapshot: (project: string, id: string) => call<void>("RemoveSnapshot", project, id),
  builds: (project: string) => call<Build[]>("Builds", project),
  buildSteps: (ref: string) => call<BuildStep[]>("BuildSteps", ref),
  linkProjects: (from: string, to: string) => call<void>("LinkProjects", from, to),
  unlinkProjects: (from: string, to: string) => call<void>("UnlinkProjects", from, to),
  startWithNeeds: (project: string) => call<void>("StartWithNeeds", project),
  startWorkspace: (project: string) => call<void>("StartWorkspace", project),
  stopWorkspace: (project: string) => call<void>("StopWorkspace", project),
  projectItems: (name: string) => call<Group>("ProjectItems", name),
  cleanupPlan: () => call<{ sections: Section[] }>("CleanupPlan"),
  remove: (items: Removal[]) => call<Removed[]>("Remove", items),
};
