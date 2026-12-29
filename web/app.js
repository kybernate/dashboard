/* =====================================================================
   Kybernate Dashboard
   GPU inventory, topology and reservations from the GPUNode resources.
   ===================================================================== */
(() => {
  'use strict';
  const $ = id => document.getElementById(id);
  const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const gib = bytes => (bytes || 0) / 1024 ** 3;
  const POLL_MS = 5000;
  const STALE_MS = 3 * 60 * 1000;

  /* ---------- Language ---------- */
  const I18N = {
    en: {
      signIn: 'Sign in', signOut: 'Sign out', token: 'Token', signInSSO: 'Sign in with your organisation', orToken: 'or with a Kubernetes token',
      signInIntro: 'Enter a Kubernetes bearer token. The dashboard acts with this token, so Kubernetes RBAC decides what you can see and change.',
      tokenHow: 'How do I get a token?',
      tokenHowText: 'Create a ServiceAccount with access to the GPU inventory and request a token for it:',
      tokenRoles: '<code>kybernate-editor</code> may reserve GPUs, <code>kybernate-viewer</code> may only look.',
      nodes: 'Nodes', view: 'View', topology: 'Topology', matrix: 'Matrix', nodeDetails: 'Node details',
      cluster: 'Cluster', readOnly: 'read only', language: 'Language',
      live: 'Live', reconnecting: 'Reconnecting…', polling: 'Refresh every 5 s',
      kpiPool: 'GPUs in the pool', kpiVram: 'VRAM in the pool', kpiPending: 'reservations pending',
      kpiHeld: 'GPUs held by pods', kpiNodes: 'GPU nodes', kpiAttention: 'nodes need attention',
      noGpu: 'no GPUs', singleGpu: 'Single GPU', noGpuLabel: 'No GPU', oneGpu: 'one GPU', noGpusFound: 'no GPUs found',
      nvAll: 'NVLink all-to-all', nvAllDesc: 'every GPU connected to every other through NVLink',
      nvPairs: n => `NVLink between ${n} GPU pair${n > 1 ? 's' : ''}`, otherwise: x => `${x} otherwise`,
      pcieSys: 'PCIe across CPU sockets', pcieHb: 'PCIe through the CPU host bridge', pcieSw: 'PCIe through a switch',
      p2pPossible: 'P2P possible', noP2p: 'no P2P', p2pOverPcie: 'P2P over PCIe', pcieSwitch: 'PCIe switch',
      inPool: n => `${n} in the pool`, pendingN: n => `${n} pending`,
      stFree: 'Free', stRegular: 'Pod', stReserved: 'Kybernate', stPending: 'Pending',
      tagMig: 'MIG', tagKyb: 'KYBERNATE', tagPending: 'PENDING', tagPod: 'POD', tagFree: 'FREE',
      legendPool: 'Kybernate pool', legendPending: 'Reservation pending', legendRegular: 'Regular pods',
      mxNote: 'In the style of <code>nvidia-smi topo -m</code> · NV# = NVLink with # links · PIX = through PCIe switches · PHB = through the CPU host bridge · SYS = across CPU sockets · hover a cell for P2P support',
      mxNv: n => `NVLink with ${n} links`, mxPix: 'PCIe switch', mxPhb: 'CPU host bridge', mxSys: 'across CPU sockets',
      p2pYes: 'P2P supported', p2pNo: 'no P2P',
      cardMore: n => `+${n} more`, cardJoins: 'Joins the Kybernate pool once the pod has ended.',
      cardInPool: 'In the Kybernate pool', cardFree: 'Free for regular pods',
      cardProcs: n => `${n} process${n > 1 ? 'es' : ''} on the GPU`, cardMig: 'MIG enabled · not offered as a whole GPU',
      vram: (u, t) => `${u} / ${t} GiB VRAM`,
      reserve: 'Reserve for Kybernate', reserved: 'Reserved for Kybernate', saving: 'Saving…',
      whyRelease: 'Return the GPU to regular pods', whyReserve: 'Reserve the GPU for Kybernate',
      whyReadOnly: 'Read only: changing reservations needs the role kybernate-editor',
      whyMig: 'Kybernate does not support MIG yet', whyHeld: p => `Reserve now: the GPU joins the pool once ${p} has ended`,
      sideNode: 'Node', sideDriver: 'Driver', sideCuda: 'CUDA', sideInventory: 'Inventory', sideAgent: 'Agent',
      sidePlugin: 'Device plugin', sideCdi: 'CDI', sideRuntime: 'containerd', sideReady: 'ready', sideNoReport: 'no report', sideOff: 'off',
      profileFormat: 'Image format',
      mNames: list => `Names for clients: ${list}`, mKeys: list => `API keys: ${list}`, mNoKeys: 'No API keys',
      sidePods: 'Pods on GPUs', sideNoPods: 'No pod holds a GPU of this node.',
      kpiWorkloads: 'workloads hot · warm', stLeased: 'Leased', tagLeased: 'LEASED',
      cardLeased: 'Leased to a Kybernate workload', legendLeased: 'Leased',
      sideWorkloads: 'Workloads', sideNoWorkloads: 'No Kybernate workload yet. Pods with the RuntimeClass kybernate appear here.',
      legendHot: 'hot · GPU', legendWarm: 'warm · RAM', legendCold: 'cold · Disk',
      phase: { Pending: 'Pending', Running: 'Running', Suspending: 'Suspending', Suspended: 'Suspended', Waiting: 'Waiting for GPUs', Resuming: 'Resuming', Parking: 'Writing to disk', Disk: 'On disk', Restoring: 'Reading from disk', Exporting: 'Exporting', Exported: 'Exported', Failed: 'Failed' },
      wlOn: (node, gpus) => `${node}${gpus ? ' · GPU ' + gpus : ''}`, wlLast: (s, r) => `suspend ${s} s · resume ${r} s`,
      wlDisk: (p, r) => `to disk ${p} s · from disk ${r} s`, wlImage: i => `image ${i}`,
      suspend: 'Suspend', resume: 'Resume', toDisk: 'To disk', toExport: 'Export', wlSaving: 'Sending…',
      msgWorkload: (w, st) => `${w}: ${st === 'Suspended' ? 'suspending' : st === 'Disk' ? 'writing to disk' : st === 'Exported' ? 'exporting' : 'resuming'} requested.`,
      wlExport: (r, s) => `in the registry: ${r}${s ? ` (${s} s)` : ''}`, wlTaken: p => `continued by ${p}`, wlOpen: 'waiting for a pod with kybernate.io/migrate-from',
      wlMigrated: f => `continues ${f}`,
      sideProfile: 'Profile', profileIncomplete: m => `incomplete (${m}): shares no images`,
      profileCpu: (c, n, t) => `${c}, ${n} CPUs${t ? `, ${t} with thermal_throttle` : ''}`,
      profileSame: list => `same profile: ${list}`, profileAlone: 'no other node with this profile',
      sideTransfers: 'Registry', transferPush: 'push', transferFetch: 'fetch', imageInRegistry: 'in the registry', imageFetched: 'from the registry',
      fromRegistry: 'from the registry', builtHere: 'built here', stFetch: 'fetch, s',
      kpiTiers: 'workloads hot · warm · cold',
      sideTiers: 'Memory and disk', sideRam: 'Suspended in RAM', sideDisk: 'Images on disk', sideNoImages: 'No image on this node.',
      ofBudget: (u, b) => b ? `${u} of ${b}` : u, imageKept: 'kept',
      sideHostRam: 'Host memory', sideImageDisk: 'Disk of the images',
      meterRam: (u, b) => b ? `suspended ${u} of ${b} budget` : `suspended ${u}`,
      meterDisk: (u, b) => b ? `images ${u} of ${b} budget` : `images ${u}`,
      meterFree: f => `${f} free`, meterOther: 'other use', meterBudget: 'budget',
      imageCached: p => `${p} % in the page cache`, imageOwner: (k, n) => `${k} ${n}`,
      msgWorkloadFailed: (w, e) => `${w} could not be changed: ${e}`,
      sidePendingGpus: g => `reserved, released when the pod ends: GPU ${g}`,
      ago: s => s < 60 ? `${s} s ago` : s < 3600 ? `${Math.round(s / 60)} min ago` : `${Math.round(s / 3600)} h ago`, never: 'never',
      issueNoReport: 'The node agent has not reported an inventory yet.',
      issueInventory: (r, m) => `The last inventory failed (${r}): ${m}`,
      issueStale: a => `The inventory was last refreshed ${a}. Is the node agent running? Check: kubectl -n kybernate-system get pods -o wide`,
      issueConflict: 'Another device plugin, usually NVIDIA’s, serves nvidia.com/gpu on this node. Kybernate does not offer the GPUs until it is removed. With K3s: kubectl -n kube-system delete helmchart nvidia-device-plugin',
      issuePlugin: (r, m) => `The device plugin is not registered with the kubelet (${r}): ${m}`,
      issueCdi: m => `The CDI specification is incomplete, so GPUs cannot be handed to pods: ${m}`,
      issueMig: g => `GPU ${g} has MIG enabled and is not offered.`,
      issuesTitle: 'This node needs attention',
      msgReservedHeld: (g, n, p) => `GPU ${g} on ${n} is reserved. It joins the Kybernate pool once ${p} has ended.`,
      msgReserved: (g, n) => `GPU ${g} on ${n} is now in the Kybernate pool. Regular pods no longer get it.`,
      msgReleased: (g, n) => `GPU ${g} on ${n} is available to regular pods again.`,
      msgFailed: (g, e) => `GPU ${g} could not be changed: ${e}`,
      sessionEnded: 'Your session has ended. Sign in again.',
      signInError: {
        expired: 'The sign-in took too long or was started elsewhere. Start again.',
        refused: 'The identity provider refused the sign-in.',
        failed: 'The sign-in failed. The log of the dashboard shows the reason.',
        'too-large': 'Your ID token is too large for browser cookies. Ask your administrator to limit the groups in the token.',
      },
      sideModels: 'Models', sideNoModels: 'No model on this node.',
      modelPhase: { Pending: 'Pending', Building: 'Building', Ready: 'Ready', Failed: 'Failed', Unavailable: 'Unavailable' },
      mdReplicas: (r, s, p) => `${r} running · ${s} standby · plan ${p}`, mdQueued: n => `${n} waiting`,
      mdOthers: list => `also on ${list}`, mdOn: (r, s) => `${r} running, ${s} standby`,
      mdCache: 'image cached', mdLast: (src, sec, node) => `last start ${src === 'Standby' ? 'from standby' : 'from image'}${node ? ' on ' + node : ''} in ${sec} s`,
      mdEvicted: e => `ended for it: ${e}`, mdDemand: d => `${d} demand events per hour`,
      modeNodes: 'Nodes', modeModels: 'Models', viewSwitch: 'View',
      mSearch: 'Filter models', mAllNs: 'All namespaces', mNone: 'No models.', mSelect: 'Select a model on the left.',
      mSummary: (r, s, q) => `${r} running · ${s} standby${q ? ` · ${q} waiting` : ''}`,
      temp: { hot: 'hot', warm: 'warm', cold: 'cold', none: 'no image' },
      mNodes: 'Nodes', mPods: 'Pods', mStats: 'Demand and start times', mSettings: 'Settings', mTemplate: 'Pod template (read only)',
      colNode: 'Node', colImage: 'Image', colReplicas: 'Running', colStandby: 'Standby', colPlan: 'Plan', colStart: 'Next start',
      colPod: 'Pod', colRole: 'Role', colPhase: 'Phase', colGPUs: 'GPUs',
      src: { Standby: 'from standby', Cache: 'from page cache', Disk: 'from disk', Fetch: 'after a fetch', Build: 'after a build', Building: 'image being built', NoRoom: 'no room', Limit: 'at its limit', Unavailable: 'unavailable' },
      secs: s => `~${s} s`, gpusFree: n => `${n} GPUs free`, evicts: list => `ends ${list}`, fastest: 'fastest', cached: p => `${p} % in page cache`,
      aWake: 'Wake', aEndIdle: 'End idle replicas', aEnd: 'End', aBuild: 'Build here', aSave: 'Save',
      whyNoRight: 'Needs the role kybernate-editor', whyManaged: by => `Managed by ${by}`,
      managed: by => `Managed by ${by}: change the settings there. Actions stay possible.`,
      lastAction: (kind, ok, msg) => `Last action ${kind}: ${ok ? 'done' : 'refused'}. ${msg}`,
      sent: a => `Sent: ${a}. The gateway carries it out.`, saved: 'Saved.', unchanged: 'Nothing changed.',
      changedMeanwhile: 'Not saved: someone else changed the settings meanwhile. The form now shows the current values. Enter your changes again.', failed: e => `Failed: ${e}`,
      fMinReplicas: 'Min. replicas', fMaxReplicas: 'Max. replicas', fMinStandby: 'Min. standby', fMaxStandby: 'Max. standby', fNodes: 'Nodes of the placement',
      fNodesAll: 'none selected: every node whose pool fits', fNodeGone: 'no GPU node now', fNodeFixed: 'set by spec.nodeName',
      stRate: 'requests per second', stDemand: 'demand events per hour', stStandby: 'start from standby, s', stCache: 'start from page cache, s',
      stDisk: 'start from disk, s', stBuild: 'build, s', week: 'Demand over the week (UTC, Monday first)', perNode: 'Start times per node, s',
      days: ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'], openModel: 'Open in the model view',
      emptyTitle: 'No GPU nodes yet',
      emptyText: 'Kybernate’s node agent creates a GPUNode for every node labelled <code>nvidia.com/gpu.present=true</code>. Check that Kybernate is installed and the agent runs: <code>kubectl -n kybernate-system get pods</code>.',
      noAccess: 'No access to the GPU inventory', notInstalled: 'Kybernate is not installed',
      topoLabel: n => `Topology of ${n}`, matrixLabel: 'GPU connection matrix',
    },
    de: {
      signIn: 'Anmelden', signOut: 'Abmelden', token: 'Token', signInSSO: 'Mit deiner Organisation anmelden', orToken: 'oder mit einem Kubernetes-Token',
      signInIntro: 'Gib einen Kubernetes-Bearer-Token ein. Das Dashboard handelt mit diesem Token, Kubernetes-RBAC entscheidet also, was du sehen und ändern darfst.',
      tokenHow: 'Wie bekomme ich einen Token?',
      tokenHowText: 'Lege einen ServiceAccount mit Zugriff auf das GPU-Inventar an und fordere einen Token dafür an:',
      tokenRoles: '<code>kybernate-editor</code> darf GPUs reservieren, <code>kybernate-viewer</code> nur ansehen.',
      nodes: 'Nodes', view: 'Ansicht', topology: 'Topologie', matrix: 'Matrix', nodeDetails: 'Node-Details',
      cluster: 'Cluster', readOnly: 'nur lesen', language: 'Sprache',
      live: 'Live', reconnecting: 'Verbinde neu …', polling: 'Abfrage alle 5 s',
      kpiPool: 'GPUs im Pool', kpiVram: 'VRAM im Pool', kpiPending: 'Reservierungen offen',
      kpiHeld: 'GPUs bei Pods', kpiNodes: 'GPU-Nodes', kpiAttention: 'Nodes mit Problemen',
      noGpu: 'keine GPUs', singleGpu: 'Eine GPU', noGpuLabel: 'Keine GPU', oneGpu: 'eine GPU', noGpusFound: 'keine GPUs gefunden',
      nvAll: 'NVLink alle-zu-allen', nvAllDesc: 'jede GPU über NVLink mit jeder anderen verbunden',
      nvPairs: n => `NVLink zwischen ${n} GPU-${n > 1 ? 'Paaren' : 'Paar'}`, otherwise: x => `sonst ${x}`,
      pcieSys: 'PCIe über CPU-Sockel hinweg', pcieHb: 'PCIe über die Host Bridge der CPU', pcieSw: 'PCIe über einen Switch',
      p2pPossible: 'P2P möglich', noP2p: 'kein P2P', p2pOverPcie: 'P2P über PCIe', pcieSwitch: 'PCIe-Switch',
      inPool: n => `${n} im Pool`, pendingN: n => `${n} wartend`,
      stFree: 'Frei', stRegular: 'Pod', stReserved: 'Kybernate', stPending: 'Wartet',
      tagMig: 'MIG', tagKyb: 'KYBERNATE', tagPending: 'WARTET', tagPod: 'POD', tagFree: 'FREI',
      legendPool: 'Kybernate-Pool', legendPending: 'Reservierung wartet', legendRegular: 'Reguläre Pods',
      mxNote: 'Im Stil von <code>nvidia-smi topo -m</code> · NV# = NVLink mit # Links · PIX = über PCIe-Switches · PHB = über die Host Bridge der CPU · SYS = über CPU-Sockel hinweg · Zelle zeigt beim Überfahren, ob P2P geht',
      mxNv: n => `NVLink mit ${n} Links`, mxPix: 'PCIe-Switch', mxPhb: 'Host Bridge der CPU', mxSys: 'über CPU-Sockel hinweg',
      p2pYes: 'P2P möglich', p2pNo: 'kein P2P',
      cardMore: n => `+${n} weitere`, cardJoins: 'Kommt in den Kybernate-Pool, sobald der Pod beendet ist.',
      cardInPool: 'Im Kybernate-Pool', cardFree: 'Frei für reguläre Pods',
      cardProcs: n => `${n} ${n > 1 ? 'Prozesse' : 'Prozess'} auf der GPU`, cardMig: 'MIG aktiv · wird nicht als ganze GPU angeboten',
      vram: (u, t) => `${u} / ${t} GiB VRAM`,
      reserve: 'Für Kybernate reservieren', reserved: 'Für Kybernate reserviert', saving: 'Speichert …',
      whyRelease: 'GPU an reguläre Pods zurückgeben', whyReserve: 'GPU für Kybernate reservieren',
      whyReadOnly: 'Nur lesen: Reservierungen ändern erfordert die Rolle kybernate-editor',
      whyMig: 'Kybernate unterstützt MIG noch nicht', whyHeld: p => `Jetzt reservieren: Die GPU kommt in den Pool, sobald ${p} beendet ist`,
      sideNode: 'Node', sideDriver: 'Treiber', sideCuda: 'CUDA', sideInventory: 'Inventar', sideAgent: 'Agent',
      sidePlugin: 'Device-Plugin', sideCdi: 'CDI', sideRuntime: 'containerd', sideReady: 'bereit', sideNoReport: 'keine Meldung', sideOff: 'aus',
      profileFormat: 'Abbildformat',
      mNames: list => `Namen für Clients: ${list}`, mKeys: list => `API-Keys: ${list}`, mNoKeys: 'Keine API-Keys',
      sidePods: 'Pods auf GPUs', sideNoPods: 'Kein Pod belegt eine GPU dieses Nodes.',
      kpiWorkloads: 'Workloads hot · warm', stLeased: 'Geleast', tagLeased: 'GELEAST',
      cardLeased: 'An einen Kybernate-Workload geleast', legendLeased: 'Geleast',
      sideWorkloads: 'Workloads', sideNoWorkloads: 'Noch kein Kybernate-Workload. Pods mit der RuntimeClass kybernate erscheinen hier.',
      legendHot: 'hot · GPU', legendWarm: 'warm · RAM', legendCold: 'cold · Disk',
      phase: { Pending: 'Wartet auf Start', Running: 'Läuft', Suspending: 'Wird ausgelagert', Suspended: 'Ausgelagert', Waiting: 'Wartet auf GPUs', Resuming: 'Wird fortgesetzt', Parking: 'Wird auf Disk geschrieben', Disk: 'Auf Disk', Restoring: 'Wird von Disk gelesen', Exporting: 'Wird exportiert', Exported: 'Exportiert', Failed: 'Fehler' },
      wlOn: (node, gpus) => `${node}${gpus ? ' · GPU ' + gpus : ''}`, wlLast: (s, r) => `auslagern ${s} s · fortsetzen ${r} s`,
      wlDisk: (p, r) => `auf Disk ${p} s · von Disk ${r} s`, wlImage: i => `Abbild ${i}`,
      suspend: 'Auslagern', resume: 'Fortsetzen', toDisk: 'Auf Disk', toExport: 'Exportieren', wlSaving: 'Sendet …',
      msgWorkload: (w, st) => `${w}: ${st === 'Suspended' ? 'Auslagern' : st === 'Disk' ? 'Schreiben auf Disk' : st === 'Exported' ? 'Export' : 'Fortsetzen'} angefordert.`,
      wlExport: (r, s) => `in der Registry: ${r}${s ? ` (${s} s)` : ''}`, wlTaken: p => `fortgesetzt von ${p}`, wlOpen: 'wartet auf einen Pod mit kybernate.io/migrate-from',
      wlMigrated: f => `setzt ${f} fort`,
      sideProfile: 'Profil', profileIncomplete: m => `unvollständig (${m}): teilt keine Abbilder`,
      profileCpu: (c, n, t) => `${c}, ${n} CPUs${t ? `, ${t} mit thermal_throttle` : ''}`,
      profileSame: list => `gleiches Profil: ${list}`, profileAlone: 'kein anderer Node mit diesem Profil',
      sideTransfers: 'Registry', transferPush: 'Push', transferFetch: 'Holen', imageInRegistry: 'in der Registry', imageFetched: 'aus der Registry',
      fromRegistry: 'aus der Registry', builtHere: 'hier gebaut', stFetch: 'Holen, s',
      kpiTiers: 'Workloads hot · warm · cold',
      sideTiers: 'Speicher und Disk', sideRam: 'Ausgelagert im RAM', sideDisk: 'Abbilder auf Disk', sideNoImages: 'Kein Abbild auf diesem Node.',
      ofBudget: (u, b) => b ? `${u} von ${b}` : u, imageKept: 'behalten',
      sideHostRam: 'Host-RAM', sideImageDisk: 'Disk der Abbilder',
      meterRam: (u, b) => b ? `ausgelagert ${u} von ${b} Budget` : `ausgelagert ${u}`,
      meterDisk: (u, b) => b ? `Abbilder ${u} von ${b} Budget` : `Abbilder ${u}`,
      meterFree: f => `${f} frei`, meterOther: 'andere Nutzung', meterBudget: 'Budget',
      imageCached: p => `${p} % im Page-Cache`, imageOwner: (k, n) => `${k} ${n}`,
      msgWorkloadFailed: (w, e) => `${w} konnte nicht geändert werden: ${e}`,
      sidePendingGpus: g => `reserviert, frei sobald der Pod endet: GPU ${g}`,
      ago: s => s < 60 ? `vor ${s} s` : s < 3600 ? `vor ${Math.round(s / 60)} min` : `vor ${Math.round(s / 3600)} h`, never: 'nie',
      issueNoReport: 'Der Node-Agent hat noch kein Inventar gemeldet.',
      issueInventory: (r, m) => `Das letzte Inventar ist fehlgeschlagen (${r}): ${m}`,
      issueStale: a => `Das Inventar wurde zuletzt ${a} aktualisiert. Läuft der Node-Agent? Prüfen: kubectl -n kybernate-system get pods -o wide`,
      issueConflict: 'Ein anderes Device-Plugin, meist das von NVIDIA, bietet auf diesem Node nvidia.com/gpu an. Kybernate bietet die GPUs erst an, wenn es entfernt ist. Bei K3s: kubectl -n kube-system delete helmchart nvidia-device-plugin',
      issuePlugin: (r, m) => `Das Device-Plugin ist nicht beim Kubelet registriert (${r}): ${m}`,
      issueCdi: m => `Die CDI-Spezifikation ist unvollständig, GPUs können nicht an Pods gegeben werden: ${m}`,
      issueMig: g => `Auf GPU ${g} ist MIG aktiv, sie wird nicht angeboten.`,
      issuesTitle: 'Dieser Node braucht Aufmerksamkeit',
      msgReservedHeld: (g, n, p) => `GPU ${g} auf ${n} ist reserviert. Sie kommt in den Kybernate-Pool, sobald ${p} beendet ist.`,
      msgReserved: (g, n) => `GPU ${g} auf ${n} ist jetzt im Kybernate-Pool. Reguläre Pods bekommen sie nicht mehr.`,
      msgReleased: (g, n) => `GPU ${g} auf ${n} steht regulären Pods wieder zur Verfügung.`,
      msgFailed: (g, e) => `GPU ${g} konnte nicht geändert werden: ${e}`,
      sessionEnded: 'Deine Sitzung ist abgelaufen. Bitte melde dich neu an.',
      signInError: {
        expired: 'Die Anmeldung hat zu lange gedauert oder wurde woanders gestartet. Beginne sie neu.',
        refused: 'Der Identitätsanbieter hat die Anmeldung abgelehnt.',
        failed: 'Die Anmeldung ist fehlgeschlagen. Den Grund zeigt das Log des Dashboards.',
        'too-large': 'Dein ID-Token ist zu groß für Browser-Cookies. Bitte die Administration, die Gruppen im Token zu begrenzen.',
      },
      sideModels: 'Modelle', sideNoModels: 'Kein Modell auf diesem Node.',
      modelPhase: { Pending: 'Wartet', Building: 'Abbild entsteht', Ready: 'Bereit', Failed: 'Fehler', Unavailable: 'Nicht verfügbar' },
      mdReplicas: (r, s, p) => `${r} aktiv · ${s} in Bereitschaft · Plan ${p}`, mdQueued: n => `${n} wartend`,
      mdOthers: list => `auch auf ${list}`, mdOn: (r, s) => `${r} aktiv, ${s} in Bereitschaft`,
      mdCache: 'Abbild im Page-Cache', mdLast: (src, sec, node) => `letzter Start ${src === 'Standby' ? 'aus der Bereitschaft' : 'aus dem Abbild'}${node ? ' auf ' + node : ''} in ${sec} s`,
      mdEvicted: e => `dafür beendet: ${e}`, mdDemand: d => `${d} Bedarfsereignisse pro Stunde`,
      modeNodes: 'Nodes', modeModels: 'Modelle', viewSwitch: 'Ansicht',
      mSearch: 'Modelle filtern', mAllNs: 'Alle Namespaces', mNone: 'Keine Modelle.', mSelect: 'Wähle links ein Modell.',
      mSummary: (r, s, q) => `${r} aktiv · ${s} in Bereitschaft${q ? ` · ${q} wartend` : ''}`,
      temp: { hot: 'aktiv', warm: 'bereit im RAM', cold: 'auf Disk', none: 'ohne Abbild' },
      mNodes: 'Nodes', mPods: 'Pods', mStats: 'Bedarf und Startzeiten', mSettings: 'Einstellungen', mTemplate: 'Pod-Template (nur lesen)',
      colNode: 'Node', colImage: 'Abbild', colReplicas: 'Aktiv', colStandby: 'Bereitschaft', colPlan: 'Plan', colStart: 'Nächster Start',
      colPod: 'Pod', colRole: 'Rolle', colPhase: 'Phase', colGPUs: 'GPUs',
      src: { Standby: 'aus Bereitschaft', Cache: 'aus Page-Cache', Disk: 'von Disk', Fetch: 'nach dem Holen', Build: 'nach Build', Building: 'Abbild entsteht', NoRoom: 'kein Platz', Limit: 'am Limit', Unavailable: 'nicht verfügbar' },
      secs: s => `~${s} s`, gpusFree: n => `${n} GPUs frei`, evicts: list => `beendet ${list}`, fastest: 'am schnellsten', cached: p => `${p} % im Page-Cache`,
      aWake: 'Aufwecken', aEndIdle: 'Untätige beenden', aEnd: 'Beenden', aBuild: 'Hier bauen', aSave: 'Speichern',
      whyNoRight: 'Erfordert die Rolle kybernate-editor', whyManaged: by => `Verwaltet von ${by}`,
      managed: by => `Verwaltet von ${by}: Einstellungen dort ändern. Aktionen bleiben möglich.`,
      lastAction: (kind, ok, msg) => `Letzte Aktion ${kind}: ${ok ? 'ausgeführt' : 'abgelehnt'}. ${msg}`,
      sent: a => `Gesendet: ${a}. Das Gateway führt es aus.`, saved: 'Gespeichert.', unchanged: 'Nichts geändert.',
      changedMeanwhile: 'Nicht gespeichert: Jemand anderes hat die Einstellungen inzwischen geändert. Das Formular zeigt jetzt die aktuellen Werte. Trage deine Änderungen neu ein.', failed: e => `Fehlgeschlagen: ${e}`,
      fMinReplicas: 'Min. Repliken', fMaxReplicas: 'Max. Repliken', fMinStandby: 'Min. Bereitschaft', fMaxStandby: 'Max. Bereitschaft', fNodes: 'Nodes der Platzierung',
      fNodesAll: 'keiner gewählt: jeder Node mit passendem Pool', fNodeGone: 'derzeit kein GPU-Node', fNodeFixed: 'durch spec.nodeName gesetzt',
      stRate: 'Anfragen pro Sekunde', stDemand: 'Bedarfsereignisse pro Stunde', stStandby: 'Start aus Bereitschaft, s', stCache: 'Start aus Page-Cache, s',
      stDisk: 'Start von Disk, s', stBuild: 'Build, s', week: 'Bedarf über die Woche (UTC, ab Montag)', perNode: 'Startzeiten pro Node, s',
      days: ['Mo', 'Di', 'Mi', 'Do', 'Fr', 'Sa', 'So'], openModel: 'In der Modellansicht öffnen',
      emptyTitle: 'Noch keine GPU-Nodes',
      emptyText: 'Der Node-Agent von Kybernate legt für jeden Node mit dem Label <code>nvidia.com/gpu.present=true</code> einen GPUNode an. Prüfe, ob Kybernate installiert ist und der Agent läuft: <code>kubectl -n kybernate-system get pods</code>.',
      noAccess: 'Kein Zugriff auf das GPU-Inventar', notInstalled: 'Kybernate ist nicht installiert',
      topoLabel: n => `Topologie von ${n}`, matrixLabel: 'Verbindungsmatrix der GPUs',
    },
  };
  const storage = {
    get(k) { try { return localStorage.getItem(k); } catch { return null; } },
    set(k, v) { try { localStorage.setItem(k, v); } catch { /* private mode */ } },
  };
  let lang = storage.get('kybernate-lang') || ((navigator.language || 'en').toLowerCase().startsWith('de') ? 'de' : 'en');
  let num = new Intl.NumberFormat(lang, { maximumFractionDigits: 1 });
  const t = (key, ...args) => {
    const v = (I18N[lang] && I18N[lang][key]) ?? I18N.en[key];
    return typeof v === 'function' ? v(...args) : v;
  };
  const tPhase = p => (t('phase') || {})[p] || p || '–';
  function applyStaticTexts() {
    document.documentElement.lang = lang;
    for (const el of document.querySelectorAll('[data-i18n]')) el.textContent = t(el.dataset.i18n);
    for (const el of document.querySelectorAll('[data-i18n-html]')) el.innerHTML = t(el.dataset.i18nHtml);
    for (const el of document.querySelectorAll('[data-i18n-aria]')) el.setAttribute('aria-label', t(el.dataset.i18nAria));
    $('lang').textContent = lang === 'de' ? 'EN' : 'DE';
    $('lang').title = t('language');
  }

  const state = {
    session: null,
    nodes: [],
    workloads: [],
    models: [],
    wlBusy: new Set(),
    sel: null,
    view: 'topo',
    msg: '',
    msgError: false,
    busy: new Set(),
    lastJSON: '',
    timer: null,
    events: null,
    retry: null, // timer that opens the event stream again
    retryMs: 0,
    live: 'off', // off | live | reconnecting | polling
    mode: 'nodes', // nodes | models
    selModel: null,
    mFilter: '',
    mNs: '',
    mBusy: new Set(),
    mMsg: '',
    mMsgError: false,
    form: null, // the model, generation and values the settings form was filled from
  };

  /* ---------- API ---------- */
  async function api(path, { method = 'GET', body } = {}) {
    const opts = { method, credentials: 'same-origin', headers: {} };
    if (method !== 'GET') opts.headers['X-Kybernate-Request'] = '1';
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    const res = await fetch(path, opts);
    let data = null;
    if (res.status !== 204) {
      try { data = await res.json(); } catch { data = null; }
    }
    if (!res.ok) {
      const err = new Error((data && data.error) || `HTTP ${res.status}`);
      err.status = res.status;
      throw err;
    }
    return data;
  }

  /* ---------- Derived data ---------- */
  const gpusOf = node => [...((node.status && node.status.gpus) || [])].sort((a, b) => a.index - b.index);
  const reservedIn = node => new Set((node.spec && node.spec.reservedGPUs) || []);
  const podName = p => `${p.namespace}/${p.name}`;
  const shortName = name => String(name || 'GPU').replace(/^NVIDIA\s+/, '');
  const condition = (node, type) => ((node.status && node.status.conditions) || []).find(c => c.type === type);

  function role(node, gpu) {
    const reserved = reservedIn(node).has(gpu.uuid);
    const pods = gpu.allocatedTo || [];
    const st = gpu.state || (reserved ? (pods.length ? 'PendingReservation' : 'Reserved') : (pods.length ? 'Regular' : 'Free'));
    return { reserved, pods, st };
  }

  function linkOf(a, b) {
    return (a.links || []).find(l => l.peerUUID === b.uuid) || (b.links || []).find(l => l.peerUUID === a.uuid) || null;
  }

  function pcieDesc(types) {
    if (types.has('System')) return t('pcieSys');
    if (types.has('PCIeHostBridge')) return t('pcieHb');
    return t('pcieSw');
  }

  // How the GPUs of a node are connected, in the categories of the draft.
  function fabric(node) {
    const g = gpusOf(node);
    if (g.length < 2) return { key: 'single', label: g.length ? t('singleGpu') : t('noGpuLabel'), desc: g.length ? t('oneGpu') : t('noGpusFound'), other: new Set() };
    let pairs = 0, nv = 0, p2p = true;
    const other = new Set();
    for (let i = 0; i < g.length; i++) for (let j = i + 1; j < g.length; j++) {
      pairs++;
      const l = linkOf(g[i], g[j]);
      const type = (l && l.type) || 'System';
      if (type === 'NVLink') nv++;
      else { other.add(type); if (!(l && l.p2p)) p2p = false; }
    }
    if (nv === pairs && g.length > 2) return { key: 'nvswitch', label: t('nvAll'), desc: t('nvAllDesc'), other };
    if (nv > 0) return { key: 'pairs', label: 'NVLink', desc: t('nvPairs', nv) + (other.size ? ', ' + t('otherwise', pcieDesc(other)) : ''), other };
    if (other.size === 1 && other.has('PCIeSwitch')) return { key: 'p2p', label: p2p ? t('p2pOverPcie') : t('pcieSwitch'), desc: t('pcieSw') + (p2p ? ', ' + t('p2pPossible') : ''), other };
    return { key: 'pcie', label: 'PCIe', desc: `${pcieDesc(other)}, ${p2p ? t('p2pPossible') : t('noP2p')}`, other };
  }

  function summary(node) {
    const g = gpusOf(node);
    if (!g.length) return t('noGpu');
    const byName = new Map();
    for (const x of g) byName.set(shortName(x.name), (byName.get(shortName(x.name)) || 0) + 1);
    const total = g.reduce((a, x) => a + gib(x.memoryTotalBytes), 0);
    return [...byName].map(([name, n]) => `${n}× ${name}`).join(' + ') + ` · ${num.format(total)} GiB`;
  }

  function ago(ts) {
    if (!ts) return t('never');
    return t('ago', Math.max(0, Math.round((Date.now() - Date.parse(ts)) / 1000)));
  }

  // Everything that keeps a node from working as expected, most severe first.
  function issues(node) {
    const st = node.status || {};
    const out = [];
    if (!st.lastInventoryTime) return [t('issueNoReport')];
    const inv = condition(node, 'InventoryReady');
    if (inv && inv.status === 'False') out.push(t('issueInventory', inv.reason, inv.message));
    if (Date.now() - Date.parse(st.lastInventoryTime) > STALE_MS) out.push(t('issueStale', ago(st.lastInventoryTime)));
    const plugin = condition(node, 'DevicePluginReady');
    if (plugin && plugin.status === 'False') {
      out.push(plugin.reason === 'ConflictingPlugin' ? t('issueConflict') : t('issuePlugin', plugin.reason, plugin.message));
    }
    const cdi = condition(node, 'CDIReady');
    if (cdi && cdi.status === 'False') out.push(t('issueCdi', cdi.message));
    for (const g of gpusOf(node)) if (g.migEnabled) out.push(t('issueMig', g.index));
    return out;
  }

  const selNode = () => state.nodes.find(n => n.name === state.sel);

  /* ---------- Rendering ---------- */
  // A ServiceAccount signs in as system:serviceaccount:<namespace>:<name>. The header shows
  // only the name; the tooltip keeps the full user name.
  function shortUser(name) {
    const m = /^system:serviceaccount:[^:]+:(.+)$/.exec(name || '');
    return m ? m[1] : name;
  }

  function renderHeader() {
    const s = state.session;
    $('cluster').innerHTML = s && s.clusterName ? `${esc(t('cluster'))} <code>${esc(s.clusterName)}</code>` : '';
    $('user-name').hidden = !s;
    $('logout').hidden = !s;
    if (s) {
      $('user-name').textContent = shortUser(s.user.username);
      $('user-name').title = `${s.user.username}${s.access.reserve ? '' : ' · ' + t('readOnly')}`;
    }
    const live = $('live');
    live.hidden = !s || state.live === 'off';
    live.className = `live ${state.live}`;
    live.textContent = { live: t('live'), reconnecting: t('reconnecting'), polling: t('polling') }[state.live] || '';
  }

  function renderKpis() {
    let total = 0, pool = 0, poolMem = 0, pending = 0, held = 0, attention = 0;
    for (const n of state.nodes) {
      if (issues(n).length) attention++;
      for (const g of gpusOf(n)) {
        const r = role(n, g);
        total++;
        if (r.st === 'Reserved') { pool++; poolMem += gib(g.memoryTotalBytes); }
        if (r.st === 'PendingReservation') pending++;
        if (r.pods.length) held++;
      }
    }
    const kpis = [
      [`${pool} / ${total}`, t('kpiPool')],
      [`${num.format(poolMem)} GiB`, t('kpiVram')],
      [`${pending}`, t('kpiPending'), pending ? 'hot' : ''],
      [`${held}`, t('kpiHeld')],
      [`${state.nodes.length}`, t('kpiNodes')],
    ];
    if (state.workloads.length) {
      const hot = state.workloads.filter(w => w.status.phase === 'Running').length;
      const warm = state.workloads.filter(w => w.status.phase === 'Suspended' || w.status.phase === 'Waiting').length;
      const cold = state.workloads.filter(w => w.status.phase === 'Disk').length;
      const anyDisk = cold || state.nodes.some(n => n.status && n.status.tiers);
      kpis.splice(4, 0, anyDisk ? [`${hot} · ${warm} · ${cold}`, t('kpiTiers')] : [`${hot} · ${warm}`, t('kpiWorkloads')]);
    }
    if (attention) kpis.push([`${attention}`, t('kpiAttention'), 'alert']);
    $('dash-kpis').innerHTML = kpis.map(([b, s, c]) => `<div class="kpi ${c || ''}"><b>${esc(b)}</b><small>${esc(s)}</small></div>`).join('');
  }

  function renderNodes() {
    $('dash-nodes').innerHTML = `<p class="cap">${esc(t('nodes'))}</p>` + state.nodes.map(n => {
      const f = fabric(n);
      const bars = gpusOf(n).map(g => {
        const r = role(n, g);
        const cls = r.st === 'Reserved' ? 'k' : r.st === 'PendingReservation' ? 'p' : r.pods.length ? 'b' : '';
        return `<i class="${cls}" title="GPU ${g.index}: ${esc(r.st)}"></i>`;
      }).join('');
      const problems = issues(n);
      return `<button type="button" class="node-btn${problems.length ? ' problem' : ''}" data-node="${esc(n.name)}" aria-pressed="${n.name === state.sel}">
        <b>${problems.length ? `<span class="dot" title="${esc(problems[0])}"></span>` : ''}${esc(n.name)}</b>
        <small>${esc(summary(n))}</small>
        <span class="fab fab-${f.key}">${esc(f.label)}</span>
        <span class="mini-bar" aria-hidden="true">${bars}</span>
      </button>`;
    }).join('');
  }

  function topoSvg(node) {
    const g = gpusOf(node), n = g.length, f = fabric(node);
    if (!n) return `<p class="side-empty">${esc(t('noGpusFound'))}</p>`;
    // The drawing grows with the number of GPUs and only shrinks to fit.
    const W = Math.max(440, n * 124 + 40), H = 262, gap = 14;
    const cw = Math.min(110, (W - 40 - (n - 1) * gap) / n);
    const totalW = n * cw + (n - 1) * gap;
    const x0 = (W - totalW) / 2;
    const X = i => x0 + i * (cw + gap);
    const gy = 56, gh = 104, busY = 226;
    let s = `<svg width="${W}" height="${H}" viewBox="0 0 ${W} ${H}" role="img" aria-label="${esc(t('topoLabel', node.name))}">`;

    if (f.key === 'nvswitch') {
      s += `<rect x="${x0}" y="${busY - 14}" width="${totalW}" height="28" rx="8" fill="#2e365f"/><text x="${W / 2}" y="${busY + 5}" text-anchor="middle" fill="#fff" font-size="12" font-weight="700">${esc(t('nvAll'))}</text>`;
      for (let i = 0; i < n; i++) s += `<line x1="${X(i) + cw / 2}" y1="${gy + gh}" x2="${X(i) + cw / 2}" y2="${busY - 14}" stroke="#2e365f" stroke-width="5" stroke-linecap="round"/>`;
    } else if (f.key === 'p2p') {
      s += `<rect x="${W / 2 - 120}" y="${busY - 14}" width="240" height="28" rx="8" fill="#eff0f4" stroke="#9aa0b6"/><text x="${W / 2}" y="${busY + 5}" text-anchor="middle" fill="#55597a" font-size="12" font-weight="700">${esc(f.label)}</text>`;
      for (let i = 0; i < n; i++) s += `<path d="M${X(i) + cw / 2} ${gy + gh} C ${X(i) + cw / 2} ${busY - 30}, ${W / 2} ${busY - 40}, ${W / 2} ${busY - 14}" fill="none" stroke="#9aa0b6" stroke-width="3" stroke-dasharray="6 5"/>`;
    } else if (n > 1) {
      const label = f.key === 'pairs' && !f.other.size ? 'PCIe' : pcieDesc(f.other);
      s += `<line x1="${x0}" y1="${busY}" x2="${x0 + totalW}" y2="${busY}" stroke="#b8bccb" stroke-width="3" stroke-linecap="round"/><text x="${W / 2}" y="${busY + 22}" text-anchor="middle" fill="#5b6290" font-size="12">${esc(label)}</text>`;
      for (let i = 0; i < n; i++) s += `<line x1="${X(i) + cw / 2}" y1="${gy + gh}" x2="${X(i) + cw / 2}" y2="${busY}" stroke="#b8bccb" stroke-width="2"/>`;
    }

    if (f.key === 'pairs') {
      for (let i = 0; i < n; i++) for (let j = i + 1; j < n; j++) {
        const l = linkOf(g[i], g[j]);
        if (!l || l.type !== 'NVLink') continue;
        const a = X(i) + cw / 2, b = X(j) + cw / 2, h = 26 + Math.min(j - i - 1, 3) * 6;
        s += `<path d="M${a} ${gy} C ${a} ${gy - h}, ${b} ${gy - h}, ${b} ${gy}" fill="none" stroke="#2e365f" stroke-width="${Math.min(3 + (l.nvlinks || 1), 7)}" stroke-linecap="round"/>`;
        s += `<text x="${(a + b) / 2}" y="${gy - h * .75 - 4}" text-anchor="middle" font-size="10.5" font-weight="700" fill="#2e365f">NV${l.nvlinks || ''}</text>`;
      }
    }

    for (let i = 0; i < n; i++) {
      const gpu = g[i], x = X(i), r = role(node, gpu);
      const total = gib(gpu.memoryTotalBytes), used = gib(gpu.memoryUsedBytes);
      const frac = total ? Math.min(1, used / total) : 0;
      const kyb = r.st === 'Reserved', pend = r.st === 'PendingReservation';
      const fill = kyb ? '#f4f5fb' : pend ? '#fffaf5' : '#f7f7f9';
      const stroke = kyb ? '#2e365f' : pend ? '#f0913f' : '#b8bccb';
      const dash = kyb ? '' : 'stroke-dasharray="5 4"';
      const tag = gpu.migEnabled ? t('tagMig') : gpu.leasedTo ? t('tagLeased') : kyb ? t('tagKyb') : pend ? t('tagPending') : r.pods.length ? t('tagPod') : t('tagFree');
      s += `<g>
        <rect x="${x}" y="${gy}" width="${cw}" height="${gh}" rx="9" fill="${fill}" stroke="${stroke}" stroke-width="${kyb || pend ? 2.2 : 1.6}" ${dash}/>
        <text x="${x + cw / 2}" y="${gy + 20}" text-anchor="middle" font-size="12.5" font-weight="800">GPU ${gpu.index}</text>
        <text x="${x + cw / 2}" y="${gy + 37}" text-anchor="middle" font-size="9.5" fill="#5b6290" font-family="ui-monospace, Menlo, monospace">${esc(tag)}</text>
        <rect x="${x + 9}" y="${gy + 50}" width="${cw - 18}" height="8" rx="4" fill="#e4e6f0"/>
        <rect x="${x + 9}" y="${gy + 50}" width="${Math.max(2, (cw - 18) * frac)}" height="8" rx="4" fill="${gpu.leasedTo ? '#d64f2d' : kyb ? '#2e365f' : '#9aa0b6'}"/>
        <text x="${x + cw / 2}" y="${gy + 76}" text-anchor="middle" font-size="10.5" fill="#1d2347" font-family="ui-monospace, Menlo, monospace">${num.format(used)}/${num.format(total)}G</text>
      </g>`;
      const holders = gpu.leasedTo ? [gpu.leasedTo] : r.pods;
      if (holders.length) {
        const label = holders[0].name + (holders.length > 1 ? ` +${holders.length - 1}` : '');
        const max = Math.max(4, Math.floor(cw / 6.2));
        s += `<text x="${x + cw / 2}" y="${gy + 95}" text-anchor="middle" font-size="9.5" fill="#7a7f99" font-weight="700">${esc(label.length > max ? label.slice(0, max - 1) + '…' : label)}</text>`;
      }
    }
    s += '</svg>';

    const legend = {
      nvswitch: `<span><i class="sw"></i>${esc(t('nvAll'))}</span>`,
      pairs: '<span><i></i>NVLink</span><span><i class="pcie"></i>PCIe</span>',
      p2p: `<span><i class="p2p"></i>${esc(t('pcieSwitch'))}</span>`,
      pcie: '<span><i class="pcie"></i>PCIe</span>',
      single: '',
    }[f.key];
    return s + `<div class="topo-legend">${legend}<span><i class="box"></i>${esc(t('legendPool'))}</span><span><i class="box pend"></i>${esc(t('legendPending'))}</span><span><i class="box k8s"></i>${esc(t('legendRegular'))}</span></div>`;
  }

  function matrix(node) {
    const g = gpusOf(node);
    const code = (a, b) => {
      if (a === b) return ['X', 'x', ''];
      const l = linkOf(a, b);
      const p2p = l && l.p2p ? t('p2pYes') : t('p2pNo');
      switch (l && l.type) {
        case 'NVLink': return [`NV${l.nvlinks || ''}`, 'nv', `${t('mxNv', l.nvlinks || '?')} · ${p2p}`];
        case 'PCIeSwitch': return ['PIX', 'pix', `${t('mxPix')} · ${p2p}`];
        case 'PCIeHostBridge': return ['PHB', 'phb', `${t('mxPhb')} · ${p2p}`];
        default: return ['SYS', 'sys', `${t('mxSys')} · ${p2p}`];
      }
    };
    let h = `<table aria-label="${esc(t('matrixLabel'))}"><thead><tr><th></th>` + g.map(x => `<th scope="col">GPU${x.index}</th>`).join('') + '</tr></thead><tbody>';
    for (const a of g) h += `<tr><th scope="row">GPU${a.index}</th>` + g.map(b => { const [c, k, ti] = code(a, b); return `<td class="${k}" title="${esc(ti)}">${c}</td>`; }).join('') + '</tr>';
    h += '</tbody></table>';
    h += `<p class="mx-note">${t('mxNote')}</p>`;
    return h;
  }

  function gpuCard(node, gpu) {
    const r = role(node, gpu);
    const total = gib(gpu.memoryTotalBytes), used = gib(gpu.memoryUsedBytes);
    const cls = (r.st === 'Reserved' ? 'kyb' : r.st === 'PendingReservation' ? 'pending' : r.pods.length ? 'busy' : '') + (gpu.leasedTo ? ' hot' : '');
    let badge = { Reserved: t('stReserved'), PendingReservation: t('stPending'), Regular: t('stRegular'), Free: t('stFree') }[r.st] || r.st;
    if (gpu.leasedTo) badge = t('stLeased');

    let pod;
    if (r.pods.length) {
      const first = r.pods[0];
      pod = `<b>${esc(podName(first))}</b>${first.container ? ' · ' + esc(first.container) : ''}${r.pods.length > 1 ? ' · ' + esc(t('cardMore', r.pods.length - 1)) : ''}`;
      if (r.st === 'PendingReservation') pod += `<br>${esc(t('cardJoins'))}`;
    } else if (gpu.leasedTo) {
      pod = `<b>${esc(podName(gpu.leasedTo))}</b>${gpu.leasedTo.container ? ' · ' + esc(gpu.leasedTo.container) : ''}<br>${esc(t('cardLeased'))}`;
    } else {
      pod = esc(r.st === 'Reserved' ? t('cardInPool') : t('cardFree'));
    }
    if (gpu.processCount) pod += `<br>${esc(t('cardProcs', gpu.processCount))}`;
    if (gpu.migEnabled) pod += `<br>${esc(t('cardMig'))}`;

    const canReserve = state.session && state.session.access.reserve;
    const busy = state.busy.has(gpu.uuid);
    let why = r.reserved ? t('whyRelease') : t('whyReserve');
    let disabled = '';
    if (!canReserve) { disabled = 'disabled'; why = t('whyReadOnly'); }
    else if (node.managedBy) { disabled = 'disabled'; why = t('whyManaged', node.managedBy); }
    else if (gpu.migEnabled && !r.reserved) { disabled = 'disabled'; why = t('whyMig'); }
    else if (busy) disabled = 'disabled';
    else if (!r.reserved && r.pods.length) why = t('whyHeld', podName(r.pods[0]));

    return `<div class="gcard ${cls}">
      <div class="gcard-h"><b>GPU ${gpu.index}</b><span class="pool-badge">${esc(badge)}</span></div>
      <div class="gcard-name">${esc(shortName(gpu.name))}${gpu.architecture ? ' · ' + esc(gpu.architecture) : ''}</div>
      <div><span class="vram">${esc(t('vram', num.format(used), num.format(total)))}</span><div class="vram-bar"><span data-w="${total ? (used / total * 100).toFixed(1) : 0}"></span></div></div>
      <div class="gcard-pod">${pod}</div>
      <label class="switch" title="${esc(why)}"><input type="checkbox" data-uuid="${esc(gpu.uuid)}" ${r.reserved ? 'checked' : ''} ${disabled}><span>${esc(busy ? t('saving') : r.reserved ? t('reserved') : t('reserve'))}</span></label>
    </div>`;
  }

  function renderMain() {
    const node = selNode();
    if (!node) return;
    const g = gpusOf(node), f = fabric(node);
    const pool = g.filter(x => role(node, x).st === 'Reserved').length;
    const pending = g.filter(x => role(node, x).st === 'PendingReservation').length;
    $('dash-node-name').textContent = node.name;
    $('dash-node-desc').textContent = `${summary(node)} · ${f.desc} · ${t('inPool', pool)}${pending ? ', ' + t('pendingN', pending) : ''}`;
    const problems = issues(node);
    $('dash-warn').hidden = !problems.length;
    $('dash-warn').innerHTML = problems.length
      ? `<b>${esc(t('issuesTitle'))}</b><ul>${problems.map(p => `<li>${esc(p)}</li>`).join('')}</ul>`
      : '';
    for (const b of document.querySelectorAll('[data-view]')) b.setAttribute('aria-pressed', b.dataset.view === state.view);
    $('dash-topo').hidden = state.view !== 'topo';
    $('dash-matrix').hidden = state.view !== 'matrix';
    if (state.view === 'topo') $('dash-topo').innerHTML = topoSvg(node);
    else $('dash-matrix').innerHTML = matrix(node);
    $('dash-gpus').innerHTML = g.map(x => gpuCard(node, x)).join('');
    for (const el of document.querySelectorAll('[data-w]')) el.style.width = `${el.dataset.w}%`;
    for (const el of document.querySelectorAll('[data-color]')) el.style.background = el.dataset.color;
    $('dash-msg').textContent = state.msg;
    $('dash-msg').classList.toggle('error', state.msgError);
  }

  function condCell(node, type) {
    const c = condition(node, type);
    if (!c) return `<dd>${esc(t('sideOff'))}</dd>`;
    return c.status === 'True' ? `<dd>${esc(t('sideReady'))}</dd>` : `<dd class="bad" title="${esc(c.message || '')}">${esc(c.reason)}</dd>`;
  }

  function renderSide() {
    const node = selNode();
    if (!node) return;
    const st = node.status || {};
    const inv = condition(node, 'InventoryReady');
    const agentOK = inv ? inv.status === 'True' : !!st.lastInventoryTime;
    let h = `<h4>${esc(t('sideNode'))}</h4><dl class="info">
      <dt>${esc(t('sideDriver'))}</dt><dd>${esc(st.driverVersion || '–')}</dd>
      <dt>${esc(t('sideCuda'))}</dt><dd>${esc(st.cudaDriverVersion || '–')}</dd>
      <dt>${esc(t('sideInventory'))}</dt><dd>${esc(ago(st.lastInventoryTime))}</dd>
      <dt>${esc(t('sideAgent'))}</dt><dd class="${agentOK ? '' : 'bad'}">${esc(agentOK ? t('sideReady') : (inv ? inv.reason : t('sideNoReport')))}</dd>
      <dt>${esc(t('sidePlugin'))}</dt>${condCell(node, 'DevicePluginReady')}
      <dt>${esc(t('sideCdi'))}</dt>${condCell(node, 'CDIReady')}
      <dt>${esc(t('sideRuntime'))}</dt>${condCell(node, 'RuntimeReady')}
    </dl>`;
    const rt = condition(node, 'RuntimeReady');
    if (rt && rt.status !== 'True' && rt.message) h += `<p class="mcard-msg">${esc(rt.message)}</p>`;

    const pods = new Map();
    for (const g of gpusOf(node)) {
      const r = role(node, g);
      for (const p of r.pods) {
        const key = `${podName(p)}/${p.container || ''}`;
        if (!pods.has(key)) pods.set(key, { p, gpus: [], pending: [] });
        pods.get(key).gpus.push(g.index);
        if (r.st === 'PendingReservation') pods.get(key).pending.push(g.index);
      }
    }
    h += `<h4>${esc(t('sidePods'))}</h4>`;
    if (!pods.size) h += `<p class="side-empty">${esc(t('sideNoPods'))}</p>`;
    for (const { p, gpus, pending } of pods.values()) {
      h += `<div class="pcard"><b>${esc(podName(p))}</b>
        <small>${p.container ? esc(p.container) + ' · ' : ''}GPU ${gpus.join(', ')}</small>
        ${pending.length ? `<small>${esc(t('sidePendingGpus', pending.join(', ')))}</small>` : ''}
      </div>`;
    }
    h += renderTiers(node);
    h += renderModels(node);
    h += renderWorkloads();
    $('dash-side').innerHTML = h;
    // The content security policy forbids style attributes; set them here.
    for (const el of $('dash-side').querySelectorAll('[data-w]')) el.style.width = `${el.dataset.w}%`;
    for (const el of $('dash-side').querySelectorAll('[data-left]')) el.style.left = `${el.dataset.left}%`;
  }

  const gb = b => `${num.format(b / 2 ** 30)} GiB`;

  // The warm and the disk tier of a node, if its node agent runs the disk tier.
  function renderTiers(node) {
    const tiers = node.status && node.status.tiers;
    if (!tiers) return '';
    let h = `<h4>${esc(t('sideTiers'))}</h4>`;
    if (tiers.ramTotalBytes || tiers.diskCapacityBytes) {
      if (tiers.ramTotalBytes) {
        h += meter(t('sideHostRam'), tiers.ramTotalBytes, tiers.ramUsedBytes || 0, tiers.ramAvailableBytes || 0, tiers.ramBudgetBytes || 0,
          t('meterRam', gb(tiers.ramUsedBytes || 0), tiers.ramBudgetBytes ? gb(tiers.ramBudgetBytes) : ''));
      }
      if (tiers.diskCapacityBytes) {
        h += meter(t('sideImageDisk'), tiers.diskCapacityBytes, tiers.diskUsedBytes || 0, tiers.diskAvailableBytes || 0, tiers.diskBudgetBytes || 0,
          t('meterDisk', gb(tiers.diskUsedBytes || 0), tiers.diskBudgetBytes ? gb(tiers.diskBudgetBytes) : ''));
      }
    } else {
      // Older node agents report no capacity.
      h += `<dl class="info">
        <dt>${esc(t('sideRam'))}</dt><dd>${esc(t('ofBudget', gb(tiers.ramUsedBytes || 0), tiers.ramBudgetBytes ? gb(tiers.ramBudgetBytes) : ''))}</dd>
        <dt>${esc(t('sideDisk'))}</dt><dd>${esc(t('ofBudget', gb(tiers.diskUsedBytes || 0), tiers.diskBudgetBytes ? gb(tiers.diskBudgetBytes) : ''))}</dd>
      </dl>`;
    }
    const images = [...(node.status.images || [])].sort((a, b) => (b.sizeBytes || 0) - (a.sizeBytes || 0));
    if (!images.length) return h + `<p class="side-empty">${esc(t('sideNoImages'))}</p>` + renderProfile(node);
    for (const img of images) {
      const parts = [img.container, `${img.gpuCount} GPU`, gb(img.sizeBytes || 0)];
      if (img.kept) parts.push(t('imageKept'));
      if (img.sizeBytes && img.cachedBytes) parts.push(t('imageCached', Math.min(100, Math.round(100 * img.cachedBytes / img.sizeBytes))));
      const meta = [];
      if (img.owner) meta.push(t('imageOwner', img.owner.kind, img.owner.name));
      if (img.registry) meta.push(img.registry.fetched ? t('imageFetched') : t('imageInRegistry'));
      if (img.creationTime) meta.push(ago(img.creationTime));
      h += `<div class="pcard"><b>${esc(img.namespace + '/' + img.pod)}</b>
        <small>${esc(parts.join(' · '))}</small>${meta.length ? `<small>${esc(meta.join(' · '))}</small>` : ''}</div>`;
    }
    return h + renderProfile(node);
  }

  // The profile of a node, the other nodes that share it, and the recent
  // pushes to and fetches from the registry.
  function renderProfile(node) {
    const p = node.status && node.status.profile;
    if (!p) return '';
    let h = `<h4>${esc(t('sideProfile'))}</h4><dl class="info">
      <dt>Hash</dt><dd class="mono">${esc(p.hash)}</dd>`;
    if (!p.complete) h += `<dt></dt><dd>${esc(t('profileIncomplete', (p.missing || []).join(', ')))}</dd>`;
    h += `<dt>Kernel</dt><dd class="mono">${esc(p.kernel || '–')}</dd>
      <dt>Driver</dt><dd class="mono">${esc(p.driver || '–')}</dd>
      <dt>GPU</dt><dd class="mono">${esc((p.gpuChips || []).join(', ') || '–')}</dd>
      <dt>CPU</dt><dd>${esc(t('profileCpu', p.cpu || '–', p.cpus || 0, p.thermalThrottleCPUs || 0))}</dd>
      <dt>${esc(t('profileFormat'))}</dt><dd class="mono">${esc(p.imageFormat || '–')}</dd></dl>`;
    const same = state.nodes.filter(n => n.name !== node.name && n.status && n.status.profile && n.status.profile.hash === p.hash).map(n => n.name);
    if (p.complete) h += `<p class="md-note">${esc(same.length ? t('profileSame', same.join(', ')) : t('profileAlone'))}</p>`;
    const ts = (node.status.transfers || []).slice(0, 5);
    if (!ts.length) return h;
    h += `<h4>${esc(t('sideTransfers'))}</h4>`;
    for (const tr of ts) {
      const cls = tr.phase === 'Succeeded' ? 'ready' : tr.phase === 'Failed' ? 'failed' : 'busy';
      const what = [tr.direction === 'Push' ? t('transferPush') : t('transferFetch')];
      if (tr.bytes) what.push(gb(tr.bytes));
      if (tr.seconds) what.push(`${tr.seconds} s`);
      if (tr.time) what.push(ago(tr.time));
      h += `<div class="pcard"><div class="mcard-h"><b>${esc(tr.namespace + '/' + tr.pod)}</b><span class="state ${cls}">${esc(tr.phase)}</span></div>
        <small class="mono">${esc(tr.reference)}</small><small>${esc(what.join(' · '))}</small>${tr.message ? `<small>${esc(tr.message)}</small>` : ''}</div>`;
    }
    return h;
  }

  // meter shows how Kybernate's part, other use and free space share a
  // node's memory or disk, with Kybernate's budget as a mark.
  function meter(title, total, ours, available, budget, label) {
    const pct = v => Math.max(0, Math.min(100, 100 * v / total)).toFixed(2);
    const other = Math.max(0, total - available - ours);
    return `<div class="meter-block">
      <div class="meter-h"><b>${esc(title)}</b><small>${esc(gb(total))}</small></div>
      <div class="meter" role="img" aria-label="${esc(`${label}, ${t('meterFree', gb(available))}`)}">
        <span class="m-kyb" data-w="${pct(ours)}"></span><span class="m-other" data-w="${pct(other)}" title="${esc(t('meterOther'))}"></span>
        ${budget ? `<i class="m-budget" data-left="${pct(budget)}" title="${esc(t('meterBudget'))}"></i>` : ''}
      </div>
      <small>${esc(label)} · ${esc(t('meterFree', gb(available)))}</small>
    </div>`;
  }

  const MODEL_CLASS = { Ready: 'ready', Building: 'busy', Pending: 'busy', Failed: 'failed', Unavailable: 'failed' };
  const fmtSec = v => { const n = parseFloat(v); return Number.isFinite(n) ? num.format(Math.round(n * 10) / 10) : '–'; };

  // The models of a node: their image there, replicas, standbys and the plan
  // of the gateway for the node. A model may run on several nodes.
  function modelOn(m, node) {
    const st = m.status || {};
    const entry = (st.nodes || []).find(n => n.name === node);
    if (entry) return entry;
    return m.spec && m.spec.nodeName === node ? { name: node, phase: st.phase } : null;
  }

  function renderModels(node) {
    if (!state.models.length) return '';
    const models = state.models.filter(m => modelOn(m, node.name));
    let h = `<h4>${esc(t('sideModels'))}</h4>`;
    if (!models.length) return h + `<p class="side-empty">${esc(t('sideNoModels'))}</p>`;
    for (const m of models) {
      const st = m.status || {};
      const here = modelOn(m, node.name);
      const plan = here.plan || {};
      const cls = MODEL_CLASS[here.phase] || 'busy';
      const others = (st.nodes || []).filter(n => n.name !== node.name);
      const la = st.lastActivation;
      const demand = st.stats && parseFloat(st.stats.demandRate);
      h += `<div class="mcard" data-open-model="${esc(m.namespace + '/' + m.name)}" title="${esc(t('openModel'))}">
        <div class="mcard-h"><b>${esc(m.namespace + '/' + m.name)}</b><span class="state ${cls}">${esc((t('modelPhase')[here.phase]) || here.phase || '–')}</span></div>
        <div class="mcard-meta">${esc(t('mdReplicas', here.replicas || 0, here.standbys || 0, plan.standby || 0))}${plan.cacheImage ? ' · ' + esc(t('mdCache')) : ''}${st.queued ? ' · ' + esc(t('mdQueued', st.queued)) : ''}</div>
        ${others.length ? `<div class="mcard-meta">${esc(t('mdOthers', others.map(n => `${n.name} (${t('mdOn', n.replicas || 0, n.standbys || 0)})`).join(', ')))}</div>` : ''}
        ${la ? `<div class="mcard-meta">${esc(t('mdLast', la.source, fmtSec(la.seconds), la.node || ''))}</div>` : ''}
        ${la && la.evicted && la.evicted.length ? `<div class="mcard-meta">${esc(t('mdEvicted', la.evicted.join(', ')))}</div>` : ''}
        ${demand ? `<div class="mcard-meta">${esc(t('mdDemand', fmtSec(demand)))}</div>` : ''}
        ${plan.reason ? `<div class="mcard-meta">${esc(plan.reason)}</div>` : ''}
        ${here.message ? `<div class="mcard-msg">${esc(here.message)}</div>` : ''}
        ${st.message && st.message !== here.message ? `<div class="mcard-msg">${esc(st.message)}</div>` : ''}
      </div>`;
    }
    return h;
  }

  const PHASE_CLASS = { Running: 'ready', Suspended: 'ram', Waiting: 'busy', Suspending: 'busy', Resuming: 'busy', Parking: 'busy', Disk: 'disk', Restoring: 'busy', Exporting: 'busy', Exported: 'disk', Pending: 'busy', Failed: 'failed' };
  const PHASE_COLOR = { ready: '#d64f2d', ram: '#f0913f', disk: '#6f7bb8', busy: '#f0913f', failed: '#a93a1e' };

  // All Kybernate workloads, as the models in the dashboard draft: the colour
  // shows where their state lives, hot in GPU memory or warm in host memory.
  function renderWorkloads() {
    let h = `<h4>${esc(t('sideWorkloads'))}</h4>`;
    h += `<div class="dash-legend"><span class="temp"><i class="t-hot"></i>${esc(t('legendHot'))}</span><span class="temp"><i class="t-warm"></i>${esc(t('legendWarm'))}</span><span class="temp"><i class="t-cold"></i>${esc(t('legendCold'))}</span></div>`;
    if (!state.workloads.length) return h + `<p class="side-empty">${esc(t('sideNoWorkloads'))}</p>`;
    const canSuspend = state.session && state.session.access.suspend;
    for (const w of state.workloads) {
      const st = w.status || {};
      const cls = PHASE_CLASS[st.phase] || 'busy';
      const key = `${w.namespace}/${w.name}`;
      const busy = state.wlBusy.has(key);
      const gpus = (st.containers || []).flatMap(c => (c.leasedGPUs && c.leasedGPUs.length ? c.leasedGPUs : c.physicalGPUs || []).slice(0, c.gpuCount));
      const node = state.nodes.find(n => n.name === st.nodeName);
      const idx = gpus.map(u => { const g = node && gpusOf(node).find(x => x.uuid === u); return g ? g.index : '?'; }).join(', ');
      // Disk is offered once the node reports its tiers, that is, runs the disk tier.
      const diskTier = !!(node && node.status && node.status.tiers);
      const btn = (to, label) => `<button type="button" data-wl="${esc(key)}" data-state="${to}" ${busy ? 'disabled' : ''}>${esc(busy ? t('wlSaving') : t(label))}</button>`;
      const actions = [];
      if (canSuspend) {
        if (st.phase === 'Running') actions.push(btn('Suspended', 'suspend'));
        const open = st.phase === 'Exported' && !(st.export && st.export.takenBy);
        if ((st.phase === 'Suspended' || st.phase === 'Waiting' || st.phase === 'Failed' || st.phase === 'Disk' || open) && w.spec.state !== 'Running') actions.push(btn('Running', 'resume'));
        if (diskTier && (st.phase === 'Running' || st.phase === 'Suspended') && w.spec.state !== 'Disk') actions.push(btn('Disk', 'toDisk'));
        const shares = !!(node && node.status && node.status.profile && node.status.profile.complete);
        // Replicas and standbys of a model start from its image anyway.
        const ofModel = state.models.some(m => m.namespace === w.namespace && ((m.status && m.status.pods) || []).some(p => p.name === w.name));
        if (diskTier && shares && !ofModel && (st.phase === 'Running' || st.phase === 'Suspended' || st.phase === 'Disk') && w.spec.state !== 'Exported') actions.push(btn('Exported', 'toExport'));
      }
      const action = busy ? btn('', 'wlSaving').replace(/data-state="[^"]*"/, '') : actions.join('');
      h += `<div class="mcard${st.nodeName === state.sel ? ' hl' : ''}" data-wl-node="${esc(st.nodeName || '')}">
        <div class="mcard-h"><b><i data-color="${PHASE_COLOR[cls]}"></i>${esc(key)}</b><span class="state ${cls}">${esc(tPhase(st.phase))}</span></div>
        <div class="mcard-meta">${esc(t('wlOn', st.nodeName || '–', idx))} · ${esc(st.isolation || 'strict')}</div>
        ${st.lastSuspendSeconds || st.lastResumeSeconds ? `<div class="mcard-meta">${esc(t('wlLast', st.lastSuspendSeconds || '–', st.lastResumeSeconds || '–'))}</div>` : ''}
        ${st.lastParkSeconds || st.lastRestoreSeconds ? `<div class="mcard-meta">${esc(t('wlDisk', st.lastParkSeconds || '–', st.lastRestoreSeconds || '–'))}</div>` : ''}
        ${st.image ? `<div class="mcard-meta">${esc(t('wlImage', st.image))}</div>` : ''}
        ${st.migratedFrom ? `<div class="mcard-meta">${esc(t('wlMigrated', st.migratedFrom))}</div>` : ''}
        ${st.export && st.phase === 'Exported' ? `<div class="mcard-meta mono">${esc(t('wlExport', st.export.reference, st.export.seconds))}</div><div class="mcard-meta">${esc(st.export.takenBy ? t('wlTaken', st.export.takenBy) : t('wlOpen'))}</div>` : ''}
        ${st.message ? `<div class="mcard-msg">${esc(st.message)}</div>` : ''}
        ${action ? `<div class="mcard-actions">${action}</div>` : ''}
      </div>`;
    }
    return h;
  }


  /* ---------- Model view ---------- */
  const mKey = m => `${m.namespace}/${m.name}`;
  const selModel = () => state.models.find(m => mKey(m) === state.selModel);
  const canModels = () => !!(state.session && state.session.access.models);
  const STARTS = ['Standby', 'Cache', 'Disk'];

  function tempOf(m) {
    const st = m.status || {};
    if (st.replicas > 0) return 'hot';
    if (st.standbys > 0) return 'warm';
    if ((st.nodes || []).some(n => n.phase === 'Ready')) return 'cold';
    return 'none';
  }

  // The node a new replica would start on fastest, by the readiness the
  // gateway reports.
  function fastestNode(m) {
    let best = null;
    for (const n of (m.status && m.status.nodes) || []) {
      const r = n.readiness;
      if (!r || !STARTS.includes(r.source)) continue;
      const sec = parseFloat(r.seconds);
      if (!Number.isFinite(sec)) continue;
      if (!best || sec < best.sec) best = { node: n.name, sec };
    }
    return best && best.node;
  }

  function imageInfo(nodeName, ns, image) {
    const node = state.nodes.find(n => n.name === nodeName);
    const img = node && ((node.status && node.status.images) || []).find(i => i.namespace === ns && i.pod === image);
    if (!img) return '';
    const pct = img.sizeBytes ? Math.round(100 * (img.cachedBytes || 0) / img.sizeBytes) : 0;
    return `${gb(img.sizeBytes)} · ${t('cached', pct)}`;
  }

  // Why an action is not possible for this user, or ''.
  function whyNot(m, spec) {
    if (!canModels()) return t('whyNoRight');
    if (spec && m.managedBy) return t('whyManaged', m.managedBy);
    return '';
  }

  function renderModelList() {
    const list = $('model-list');
    if (!list.querySelector('.model-filter')) {
      list.innerHTML = `<div class="model-filter">
          <input type="search" id="m-filter" placeholder="${esc(t('mSearch'))}" aria-label="${esc(t('mSearch'))}">
          <select id="m-ns" aria-label="Namespace"></select>
        </div>
        <div id="model-rows" class="model-rows"></div>`;
    }
    const nss = [...new Set(state.models.map(m => m.namespace))].sort();
    const sel = $('m-ns');
    const opts = `<option value="">${esc(t('mAllNs'))}</option>` + nss.map(ns => `<option value="${esc(ns)}"${ns === state.mNs ? ' selected' : ''}>${esc(ns)}</option>`).join('');
    if (sel.dataset.opts !== opts) { sel.innerHTML = opts; sel.dataset.opts = opts; }
    const q = state.mFilter.toLowerCase();
    const shown = state.models.filter(m => (!state.mNs || m.namespace === state.mNs) && (!q || mKey(m).toLowerCase().includes(q)));
    if (!shown.length) { $('model-rows').innerHTML = `<p class="side-empty">${esc(t('mNone'))}</p>`; return; }
    $('model-rows').innerHTML = shown.map(m => {
      const st = m.status || {};
      const temp = tempOf(m);
      const la = st.lastActivation;
      return `<button type="button" class="mrow" data-model="${esc(mKey(m))}" aria-pressed="${mKey(m) === state.selModel}">
        <span class="temp-dot ${temp}" title="${esc(t('temp')[temp])}"></span>
        <b>${esc(mKey(m))}</b>
        <span class="state ${MODEL_CLASS[st.phase] || 'busy'}">${esc((t('modelPhase')[st.phase]) || st.phase || '–')}</span>
        <small>${esc(t('mSummary', st.replicas || 0, st.standbys || 0, st.queued || 0))}</small>
        ${la ? `<small>${esc(t('mdLast', la.source, fmtSec(la.seconds), la.node || ''))}</small>` : ''}
      </button>`;
    }).join('');
  }

  function btn(label, attrs, why, cls = '') {
    const busy = state.mBusy.has(attrs);
    return `<button type="button" class="md-btn ${cls}" ${attrs}${why || busy ? ' disabled' : ''}${why ? ` title="${esc(why)}"` : ''}>${esc(label)}</button>`;
  }

  // The names clients send in the field model: every served name with the
  // namespace. The gateway may serve them without the namespace as well.
  function clientNames(m) {
    const spec = m.spec || {};
    const names = [m.name, ...(spec.servedNames || []).filter(n => n && n !== m.name)];
    return names.map(n => `${m.namespace}/${n}`);
  }
  function keyNames(m) {
    return (((m.spec || {}).access || {}).apiKeys || []).map(k => k.name);
  }

  function renderModelDetail() {
    const box = $('model-detail');
    const m = selModel();
    if (!m) { box.innerHTML = `<p class="side-empty">${esc(t('mSelect'))}</p>`; delete box.dataset.shown; state.form = null; return; }
    const key = mKey(m);
    if (box.dataset.shown !== key) {
      box.dataset.shown = key;
      state.form = null;
      box.innerHTML = `<div id="md-head"></div><div id="md-actions" class="md-section"></div>
        <div class="md-section"><h3>${esc(t('mNodes'))}</h3><div id="md-nodes"></div></div>
        <div class="md-section"><h3>${esc(t('mPods'))}</h3><div id="md-pods"></div></div>
        <div class="md-section"><h3>${esc(t('mSettings'))}</h3><div id="md-form"></div></div>
        <div class="md-section"><h3>${esc(t('mStats'))}</h3><div id="md-stats"></div></div>
        <details class="md-section"><summary>${esc(t('mTemplate'))}</summary><pre class="template" id="md-template"></pre></details>`;
    }
    const st = m.status || {};
    const temp = tempOf(m);
    $('md-head').innerHTML = `<div class="md-head">
        <span class="temp-dot ${temp}"></span><h2>${esc(key)}</h2>
        <span class="state ${MODEL_CLASS[st.phase] || 'busy'}">${esc((t('modelPhase')[st.phase]) || st.phase || '–')}</span>
        <span class="md-badge">${esc(t('temp')[temp])}</span>
        ${m.managedBy ? `<span class="md-badge">${esc(t('whyManaged', m.managedBy))}</span>` : ''}
        <span class="sub">${esc(t('mSummary', st.replicas || 0, st.standbys || 0, st.queued || 0))}</span>
      </div>
      ${st.message ? `<p class="mcard-msg">${esc(st.message)}</p>` : ''}
      <p class="md-note">${esc(t('mNames', clientNames(m).join(', ')))}</p>
      <p class="md-note">${esc(keyNames(m).length ? t('mKeys', keyNames(m).join(', ')) : t('mNoKeys'))}</p>`;

    const why = whyNot(m, false);
    const la = st.lastAction;
    $('md-actions').innerHTML = `<div class="md-actions">
        ${btn(t('aWake'), `data-maction="wake" data-mkey="${esc(key)}"`, why, 'primary')}
        ${btn(t('aEndIdle'), `data-maction="end-idle" data-mkey="${esc(key)}"`, why)}
        ${state.mMsg ? `<span class="md-note${state.mMsgError ? ' failed' : ''}">${esc(state.mMsg)}</span>` : ''}
      </div>
      ${la ? `<p class="md-result${la.succeeded ? '' : ' failed'}">${esc(t('lastAction', la.kind, la.succeeded, la.message || ''))}</p>` : ''}
      ${m.managedBy ? `<p class="md-note">${esc(t('managed', m.managedBy))}</p>` : ''}`;

    const fastest = fastestNode(m);
    const rows = (st.nodes || []).map(n => {
      const r = n.readiness;
      let start = '–';
      if (r) {
        const best = n.name === fastest ? ' best' : '';
        start = `<span class="ready-src ${esc(r.source)}${best}">${esc(t('src')[r.source] || r.source)}</span>
          ${r.seconds ? ` ${esc(t('secs', fmtSec(r.seconds)))}` : ''}${best ? ` <small>${esc(t('fastest'))}</small>` : ''}
          ${r.evict && r.evict.length ? `<small>${esc(t('evicts', r.evict.join(', ')))}</small>` : ''}
          ${r.reason ? `<small>${esc(r.reason)}</small>` : ''}
          <small>${esc(t('gpusFree', r.freeGPUs || 0))}</small>`;
      }
      const build = r && (r.source === 'Build') ? btn(t('aBuild'), `data-maction="build" data-mkey="${esc(key)}" data-mvalue="${esc(n.name)}"`, why, 'small') : '';
      const plan = n.plan || {};
      return `<tr>
        <td><b>${esc(n.name)}</b><small><span class="state ${MODEL_CLASS[n.phase] || 'busy'}">${esc((t('modelPhase')[n.phase]) || n.phase || '–')}</span></small>${n.message ? `<small>${esc(n.message)}</small>` : ''}</td>
        <td class="mono">${esc(n.image || '–')}<small>${esc(n.image ? imageInfo(n.name, m.namespace, n.image) : '')}</small>${n.imageSource ? `<small>${esc(n.imageSource === 'Registry' ? t('fromRegistry') : t('builtHere'))}</small>` : ''}</td>
        <td>${n.replicas || 0}</td><td>${n.standbys || 0}</td>
        <td>${plan.standby || 0}${plan.cacheImage ? ` <small>${esc(t('mdCache'))}</small>` : ''}${plan.reason ? `<small>${esc(plan.reason)}</small>` : ''}</td>
        <td>${start} ${build}</td>
      </tr>`;
    }).join('');
    $('md-nodes').innerHTML = rows ? `<div class="tbl-wrap"><table class="tbl"><thead><tr>
        <th>${esc(t('colNode'))}</th><th>${esc(t('colImage'))}</th><th>${esc(t('colReplicas'))}</th><th>${esc(t('colStandby'))}</th><th>${esc(t('colPlan'))}</th><th>${esc(t('colStart'))}</th>
      </tr></thead><tbody>${rows}</tbody></table></div>` : `<p class="side-empty">–</p>`;

    const pods = (st.pods || []).map(p => `<tr>
        <td class="mono">${esc(p.name)}</td><td>${esc(p.role)}${p.draining ? ' · drain' : ''}</td><td>${esc(p.node || '–')}</td>
        <td>${esc(tPhase(p.phase))}${p.ready ? ' · ready' : ''}</td><td class="mono">${esc((p.gpus || []).length)}</td>
        <td>${p.role === 'Replica' ? btn(t('aEnd'), `data-maction="end-replica" data-mkey="${esc(key)}" data-mvalue="${esc(p.name)}"`, why, 'small') : ''}</td>
      </tr>`).join('');
    $('md-pods').innerHTML = pods ? `<div class="tbl-wrap"><table class="tbl"><thead><tr>
        <th>${esc(t('colPod'))}</th><th>${esc(t('colRole'))}</th><th>${esc(t('colNode'))}</th><th>${esc(t('colPhase'))}</th><th>${esc(t('colGPUs'))}</th><th></th>
      </tr></thead><tbody>${pods}</tbody></table></div>` : `<p class="side-empty">–</p>`;

    // The form is filled again when the settings change, but never while
    // someone edits it: saving then reports the conflict.
    if (!state.form || state.form.key !== key || (state.form.generation !== m.generation && !Object.keys(changesIn($('model-form'))).length)) renderModelForm(m);

    const s = st.stats || {};
    const stat = (v, label) => `<div class="stat"><b>${esc(v)}</b><small>${esc(label)}</small></div>`;
    const week = s.weeklyDemand && s.weeklyDemand.length === 168 ? weekSvg(s.weeklyDemand) : '';
    const perNode = (s.nodes || []).map(n => `<tr><td>${esc(n.name)}</td><td>${fmtSec(n.standbySeconds)}</td><td>${fmtSec(n.cachedImageSeconds)}</td><td>${fmtSec(n.imageSeconds)}</td><td>${fmtSec(n.buildSeconds)}</td></tr>`).join('');
    $('md-stats').innerHTML = `<div class="stats-grid">
        ${stat(fmtSec(s.requestRate), t('stRate'))}${stat(fmtSec(s.demandRate), t('stDemand'))}
        ${stat(fmtSec(s.standbySeconds), t('stStandby'))}${stat(fmtSec(s.cachedImageSeconds), t('stCache'))}
        ${stat(fmtSec(s.imageSeconds), t('stDisk'))}${stat(fmtSec(s.buildSeconds), t('stBuild'))}${s.fetchSeconds ? stat(fmtSec(s.fetchSeconds), t('stFetch')) : ''}
      </div>
      ${week ? `<p class="md-note">${esc(t('week'))}</p>${week}` : ''}
      ${perNode ? `<p class="md-note">${esc(t('perNode'))}</p><div class="tbl-wrap"><table class="tbl"><thead><tr><th>${esc(t('colNode'))}</th><th>${esc(t('src').Standby)}</th><th>${esc(t('src').Cache)}</th><th>${esc(t('src').Disk)}</th><th>Build</th></tr></thead><tbody>${perNode}</tbody></table></div>` : ''}`;
    $('md-template').textContent = JSON.stringify((m.spec && m.spec.template) || {}, null, 2);
  }

  function renderModelForm(m) {
    const sp = m.spec || {};
    const values = { minReplicas: sp.minReplicas || 0, maxReplicas: sp.maxReplicas || 1, minStandby: sp.minStandby || 0, maxStandby: sp.maxStandby ?? 2 };
    const nodeNames = [...((sp.placement && sp.placement.nodeNames) || [])].sort();
    state.form = { key: mKey(m), generation: m.generation, values, nodeNames, nodeName: sp.nodeName || '' };
    const why = whyNot(m, true);
    const dis = why ? ' disabled' : '';
    const field = (name, label, min) => `<label>${esc(label)}<input type="number" name="${name}" min="${min}" step="1" required value="${esc(values[name])}"${dis}></label>`;
    // Nodes of the placement without a GPUNode stay in the list. Without
    // them, saving would drop them, and no node at all means every node.
    const known = new Set(state.nodes.map(n => n.name));
    const names = [...new Set([...known, ...nodeNames, ...(sp.nodeName ? [sp.nodeName] : [])])].sort();
    const nodes = names.map(n => {
      const fixed = n === sp.nodeName;
      const notes = [known.has(n) ? '' : t('fNodeGone'), fixed ? t('fNodeFixed') : ''].filter(Boolean).join(', ');
      return `<label><input type="checkbox" name="node" value="${esc(n)}"${fixed || nodeNames.includes(n) ? ' checked' : ''}${fixed ? ' disabled' : dis}>${esc(n)}${notes ? ` <small>(${esc(notes)})</small>` : ''}</label>`;
    }).join('');
    $('md-form').innerHTML = `<form class="model-form" id="model-form" data-mkey="${esc(mKey(m))}">
        ${field('minReplicas', t('fMinReplicas'), 0)}
        ${field('maxReplicas', t('fMaxReplicas'), 1)}
        ${field('minStandby', t('fMinStandby'), 0)}
        ${field('maxStandby', t('fMaxStandby'), 0)}
        <fieldset><legend>${esc(t('fNodes'))}</legend>${nodes}<small class="md-note">${esc(t('fNodesAll'))}</small></fieldset>
        <div class="md-actions"><button type="submit" class="md-btn primary"${dis}${why ? ` title="${esc(why)}"` : ''}>${esc(t('aSave'))}</button>${why ? `<span class="md-note">${esc(why)}</span>` : ''}</div>
      </form>`;
  }

  // The settings the user changed in the form, and only those.
  function changesIn(form) {
    const out = {};
    if (!form || !state.form) return out;
    for (const [name, before] of Object.entries(state.form.values)) {
      const v = form.elements[name].value;
      if (v !== String(before)) out[name] = parseInt(v, 10);
    }
    const { nodeName, nodeNames } = state.form;
    const names = [...form.querySelectorAll('input[name=node]:checked')].map(i => i.value).filter(n => n !== nodeName || nodeNames.includes(n)).sort();
    if (names.join() !== nodeNames.join()) out.nodeNames = names;
    return out;
  }

  // The weekly demand as 7 rows of 24 hours; darker means more demand.
  function weekSvg(values) {
    const max = Math.max(...values, 1);
    const cw = 14, ch = 14, left = 34;
    let cells = '';
    values.forEach((v, i) => {
      const d = Math.floor(i / 24), h = i % 24;
      const o = v ? (0.15 + 0.85 * v / max).toFixed(2) : '0.06';
      cells += `<rect x="${left + h * (cw + 2)}" y="${d * (ch + 2)}" width="${cw}" height="${ch}" rx="3" fill="#d64f2d" fill-opacity="${o}"><title>${esc(t('days')[d])} ${h}:00 · ${num.format(v / 1000)}</title></rect>`;
    });
    const days = t('days').map((d, i) => `<text x="0" y="${i * (ch + 2) + 11}" font-size="10" fill="#5b6290">${esc(d)}</text>`).join('');
    const hours = [0, 6, 12, 18, 23].map(h => `<text x="${left + h * (cw + 2)}" y="${7 * (ch + 2) + 10}" font-size="10" fill="#5b6290">${h}</text>`).join('');
    return `<svg class="week" viewBox="0 0 ${left + 24 * (cw + 2)} ${7 * (ch + 2) + 14}" role="img" aria-label="${esc(t('week'))}">${days}${cells}${hours}</svg>`;
  }

  function renderModelsView() {
    renderModelList();
    renderModelDetail();
  }

  async function modelAction(key, action, value) {
    const [ns, name] = key.split('/');
    const id = `data-maction="${action}" data-mkey="${key}"` + (value ? ` data-mvalue="${value}"` : '');
    state.mBusy.add(id);
    render();
    try {
      await api(`/api/models/${encodeURIComponent(ns)}/${encodeURIComponent(name)}/actions`, { method: 'POST', body: { action, value: value || '' } });
      state.mMsg = t('sent', action + (value ? ` ${value}` : ''));
      state.mMsgError = false;
    } catch (e) {
      if (e.status === 401) { showLogin(t('sessionEnded')); return; }
      state.mMsg = t('failed', e.message);
      state.mMsgError = true;
    } finally {
      state.mBusy.delete(id);
      if (state.live !== 'live') setTimeout(refresh, 1500);
      render();
    }
  }

  async function saveModel(form) {
    const key = form.dataset.mkey;
    const [ns, name] = key.split('/');
    const changes = changesIn(form);
    if (!Object.keys(changes).length) {
      state.mMsg = t('unchanged');
      state.mMsgError = false;
      render();
      return;
    }
    try {
      const updated = await api(`/api/models/${encodeURIComponent(ns)}/${encodeURIComponent(name)}`, { method: 'PATCH', body: { ...changes, generation: state.form.generation } });
      const m = state.models.find(x => mKey(x) === key);
      if (m && updated) { m.spec = updated.spec; m.generation = updated.generation; }
      state.mMsg = t('saved');
      state.mMsgError = false;
      state.form = null;
      state.lastJSON = '';
    } catch (e) {
      if (e.status === 401) { showLogin(t('sessionEnded')); return; }
      state.mMsg = t('failed', e.message);
      state.mMsgError = true;
      if (e.status === 409) {
        await refresh();
        const m = state.models.find(x => mKey(x) === key);
        // A model that a GitOps tool took over is refused with 409, too.
        if (m && !m.managedBy) state.mMsg = t('changedMeanwhile');
        state.form = null;
      }
    }
    render();
  }

  // Re-render while keeping the keyboard focus on the same control.
  function render() {
    const active = document.activeElement;
    let keep = null;
    if (active && active.dataset) {
      // An action button is the same only for the same model and pod or node.
      const { maction, mkey, mvalue } = active.dataset;
      if (active.dataset.uuid) keep = `[data-uuid="${CSS.escape(active.dataset.uuid)}"]`;
      else if (active.dataset.node) keep = `[data-node="${CSS.escape(active.dataset.node)}"]`;
      else if (active.dataset.view) keep = `[data-view="${CSS.escape(active.dataset.view)}"]`;
      else if (active.dataset.model) keep = `[data-model="${CSS.escape(active.dataset.model)}"]`;
      else if (maction) keep = `[data-maction="${CSS.escape(maction)}"][data-mkey="${CSS.escape(mkey)}"]${mvalue ? `[data-mvalue="${CSS.escape(mvalue)}"]` : ':not([data-mvalue])'}`;
    }
    renderHeader();
    if (!state.session) return;
    renderKpis();
    $('mode-bar').hidden = false;
    for (const b of document.querySelectorAll('[data-mode]')) b.setAttribute('aria-pressed', String(b.dataset.mode === state.mode));
    if (state.mode === 'models') {
      $('app').hidden = true;
      $('empty').hidden = true;
      $('models-app').hidden = false;
      if (!state.models.some(m => mKey(m) === state.selModel)) state.selModel = state.models.length ? mKey(state.models[0]) : null;
      renderModelsView();
      if (keep) {
        const el = document.querySelector(keep);
        if (el) el.focus({ preventScroll: true });
      }
      return;
    }
    $('models-app').hidden = true;
    if (!state.nodes.length) {
      showEmpty(t('emptyTitle'), t('emptyText'));
      return;
    }
    $('empty').hidden = true;
    $('app').hidden = false;
    renderNodes();
    renderMain();
    renderSide();
    for (const el of document.querySelectorAll('[data-color]')) el.style.background = el.dataset.color;
    if (keep) {
      const el = document.querySelector(keep);
      if (el) el.focus({ preventScroll: true });
    }
  }

  function setMsg(text, error = false) {
    state.msg = text;
    state.msgError = error;
    $('dash-msg').textContent = text;
    $('dash-msg').classList.toggle('error', error);
  }

  /* ---------- Views ---------- */
  function showLogin(error = '') {
    stopUpdates();
    state.session = null;
    $('mode-bar').hidden = true;
    $('models-app').hidden = true;
    state.nodes = [];
    state.workloads = [];
    state.models = [];
    state.lastJSON = '';
    state.live = 'off';
    renderHeader();
    $('dash-kpis').innerHTML = '';
    $('app').hidden = true;
    $('empty').hidden = true;
    $('login').hidden = false;
    $('login-error').textContent = error;
    // The sign-in methods the dashboard offers.
    api('/api/auth').then(m => {
      if (!m) return;
      $('sso').hidden = !m.oidc;
      $('login-or').hidden = !(m.oidc && m.token);
      $('login-form').classList.toggle('no-token', !m.token);
      if (m.token) $('token').focus(); else if (m.oidc) $('sso').focus();
    }).catch(() => $('token').focus());
  }

  function showEmpty(title, html) {
    $('app').hidden = true;
    $('empty').hidden = false;
    $('empty').innerHTML = `<div class="empty-card"><h1>${esc(title)}</h1><p>${html}</p></div>`;
  }

  async function showApp() {
    $('login').hidden = true;
    renderHeader();
    await refresh();
    if (state.session) startUpdates(); // the session may have ended meanwhile
  }

  /* ---------- Data ---------- */
  function applyItems(items, workloads, models) {
    const json = JSON.stringify([items, workloads, models]);
    if (json === state.lastJSON) { renderSide(); return; }
    state.lastJSON = json;
    state.nodes = items;
    if (workloads) state.workloads = workloads;
    if (models) state.models = models;
    if (!state.nodes.some(n => n.name === state.sel)) state.sel = state.nodes.length ? state.nodes[0].name : null;
    render();
  }

  async function refresh() {
    try {
      const [data, wl, ms] = await Promise.all([api('/api/gpunodes'), api('/api/workloads').catch(() => null), api('/api/models').catch(() => null)]);
      // A list that could not be read keeps what the page shows.
      applyItems((data && data.items) || [], wl && wl.items, ms && ms.items);
    } catch (e) {
      handleError(e);
    }
  }

  function handleError(e) {
    if (e.status === 401) { showLogin(t('sessionEnded')); return; }
    if (e.status === 403 || e.status === 404) {
      renderHeader();
      showEmpty(e.status === 403 ? t('noAccess') : t('notInstalled'), esc(e.message));
      return;
    }
    setMsg(e.message, true);
  }

  // Live updates through server-sent events. While the stream does not work,
  // the dashboard polls and keeps trying to open it again: the browser does
  // so by itself only after a lost connection, not after an error status.
  const RETRY_MIN_MS = 2000;
  const RETRY_MAX_MS = 60000;
  function startUpdates() {
    stopUpdates();
    if (!window.EventSource) { startPolling(); return; }
    openStream();
  }

  function openStream() {
    const es = new EventSource('/api/gpunodes/events');
    state.events = es;
    let failures = 0;
    es.addEventListener('gpunodes', e => {
      failures = 0;
      state.retryMs = 0;
      if (state.timer) { clearInterval(state.timer); state.timer = null; }
      if (state.live !== 'live') { state.live = 'live'; renderHeader(); }
      try { const d = JSON.parse(e.data); applyItems(d.items || [], d.workloads || [], d.models || []); } catch { /* ignore a broken event */ }
    });
    es.onerror = async () => {
      failures++;
      if (es.readyState === EventSource.CLOSED || failures >= 3) {
        es.close();
        state.events = null;
        startPolling();
        state.retryMs = Math.min(RETRY_MAX_MS, state.retryMs ? 2 * state.retryMs : RETRY_MIN_MS);
        state.retry = setTimeout(openStream, state.retryMs);
      } else if (!state.timer) {
        state.live = 'reconnecting';
        renderHeader();
      }
      try {
        await api('/api/session');
      } catch (err) {
        if (err.status === 401 && state.session) showLogin(t('sessionEnded'));
      }
    };
  }

  function startPolling() {
    state.live = 'polling';
    renderHeader();
    if (!state.timer) state.timer = setInterval(() => { if (!document.hidden) refresh(); }, POLL_MS);
  }

  function stopUpdates() {
    if (state.events) state.events.close();
    state.events = null;
    clearInterval(state.timer);
    state.timer = null;
    clearTimeout(state.retry);
    state.retry = null;
    state.retryMs = 0;
  }

  async function setReservation(uuid, reserved) {
    const node = selNode();
    const gpu = node && gpusOf(node).find(g => g.uuid === uuid);
    if (!gpu) return;
    state.busy.add(uuid);
    render();
    try {
      const updated = await api(`/api/gpunodes/${encodeURIComponent(node.name)}/gpus/${encodeURIComponent(uuid)}/reservation`, { method: 'PUT', body: { reserved } });
      node.spec = updated.spec;
      node.status = updated.status;
      state.lastJSON = '';
      const pods = gpu.allocatedTo || [];
      setMsg(reserved
        ? (pods.length ? t('msgReservedHeld', gpu.index, node.name, podName(pods[0])) : t('msgReserved', gpu.index, node.name))
        : t('msgReleased', gpu.index, node.name));
    } catch (e) {
      if (e.status === 401) { showLogin(t('sessionEnded')); return; }
      setMsg(t('msgFailed', gpu.index, e.message), true);
    } finally {
      state.busy.delete(uuid);
      render();
      // Without the event stream, fetch the state the node agent reports.
      if (state.live !== 'live') setTimeout(refresh, 1200);
    }
  }

  async function setWorkloadState(key, target) {
    const [ns, name] = key.split('/');
    state.wlBusy.add(key);
    render();
    try {
      await api(`/api/workloads/${encodeURIComponent(ns)}/${encodeURIComponent(name)}/state`, { method: 'PUT', body: { state: target } });
      setMsg(t('msgWorkload', key, target));
    } catch (e) {
      if (e.status === 401) { showLogin(t('sessionEnded')); return; }
      setMsg(t('msgWorkloadFailed', key, e.message), true);
    } finally {
      state.wlBusy.delete(key);
      state.lastJSON = '';
      if (state.live !== 'live') setTimeout(refresh, 1500);
      render();
    }
  }

  /* ---------- Events ---------- */
  $('login-form').addEventListener('submit', async e => {
    e.preventDefault();
    const token = $('token').value.trim();
    if (!token) return;
    $('login-submit').disabled = true;
    $('login-error').textContent = '';
    try {
      state.session = await api('/api/login', { method: 'POST', body: { token } });
      $('token').value = '';
      await showApp();
    } catch (err) {
      $('login-error').textContent = err.message;
    } finally {
      $('login-submit').disabled = false;
    }
  });

  $('logout').addEventListener('click', async () => {
    try { await api('/api/logout', { method: 'POST' }); } catch { /* signed out locally anyway */ }
    showLogin();
  });

  $('lang').addEventListener('click', () => {
    lang = lang === 'de' ? 'en' : 'de';
    num = new Intl.NumberFormat(lang, { maximumFractionDigits: 1 });
    storage.set('kybernate-lang', lang);
    applyStaticTexts();
    state.msg = '';
    render();
  });

  $('app').addEventListener('click', e => {
    const nodeBtn = e.target.closest('[data-node]');
    if (nodeBtn) { state.sel = nodeBtn.dataset.node; setMsg(''); render(); return; }
    const openModel = e.target.closest('[data-open-model]');
    if (openModel) { state.mode = 'models'; state.selModel = openModel.dataset.openModel; render(); return; }
    const wlBtn = e.target.closest('[data-wl]');
    if (wlBtn) { setWorkloadState(wlBtn.dataset.wl, wlBtn.dataset.state); return; }
    const wlCard = e.target.closest('[data-wl-node]');
    if (wlCard && wlCard.dataset.wlNode && state.nodes.some(n => n.name === wlCard.dataset.wlNode)) { state.sel = wlCard.dataset.wlNode; render(); return; }
    const viewBtn = e.target.closest('[data-view]');
    if (viewBtn) { state.view = viewBtn.dataset.view; render(); }
  });

  $('mode-bar').addEventListener('click', e => {
    const b = e.target.closest('[data-mode]');
    if (!b) return;
    state.mode = b.dataset.mode;
    state.mMsg = '';
    render();
  });

  $('models-app').addEventListener('click', e => {
    const a = e.target.closest('[data-maction]');
    if (a) { if (!a.disabled) modelAction(a.dataset.mkey, a.dataset.maction, a.dataset.mvalue); return; }
    const row = e.target.closest('.mrow[data-model]');
    if (row) { state.selModel = row.dataset.model; state.mMsg = ''; render(); }
  });

  $('models-app').addEventListener('input', e => {
    if (e.target.id === 'm-filter') { state.mFilter = e.target.value; renderModelList(); }
  });

  $('models-app').addEventListener('change', e => {
    if (e.target.id === 'm-ns') { state.mNs = e.target.value; renderModelList(); }
  });

  $('models-app').addEventListener('submit', e => {
    const form = e.target.closest('#model-form');
    if (!form) return;
    e.preventDefault();
    saveModel(form);
  });

  $('app').addEventListener('change', e => {
    const input = e.target.closest('[data-uuid]');
    if (input) setReservation(input.dataset.uuid, input.checked);
  });

  document.addEventListener('visibilitychange', () => {
    if (!document.hidden && state.session && state.live !== 'live') refresh();
  });

  /* ---------- Start ---------- */
  applyStaticTexts();
  (async () => {
    // A failed OIDC sign-in comes back with a code in ?error=. Any link can
    // carry the parameter, so the page shows only texts of its own.
    const code = new URLSearchParams(location.search).get('error');
    const signInError = code ? (Object.hasOwn(t('signInError'), code) ? t('signInError')[code] : t('signInError').failed) : '';
    if (code) history.replaceState(null, '', location.pathname);
    try {
      state.session = await api('/api/session');
      await showApp();
    } catch (e) {
      showLogin(signInError || (e.status === 401 ? '' : e.message));
    }
  })();
})();
