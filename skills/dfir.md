# dfir CTF Playbook

This playbook is a flat markdown conversion of vendored CTF skill packs.
Provenance and source commits are recorded in skills/PROVENANCE.md.
Use this strategy first; keep durable findings in notes.md and rely on the
pre-computed artifact triage for file facts before running repeated discovery.


## Source: naravid19-claude-ctf-skills/skills/ctf-forensics/disk-and-memory.md

# CTF Forensics - Disk and Memory Analysis

## Table of Contents
- [Memory Forensics (Volatility 3)](#memory-forensics-volatility-3)
- [Disk Image Analysis](#disk-image-analysis)
- [VM Forensics (OVA/VMDK)](#vm-forensics-ovavmdk)
- [VMware Snapshot Forensics](#vmware-snapshot-forensics)
- [GIMP Raw Memory Dump Visual Inspection (INShAck 2018)](#gimp-raw-memory-dump-visual-inspection-inshack-2018)
- [Coredump Analysis](#coredump-analysis)
- [Windows KAPE Triage Analysis (UTCTF 2026)](#windows-kape-triage-analysis-utctf-2026)
- [PowerShell Ransomware Analysis](#powershell-ransomware-analysis)
- [Android Forensics](#android-forensics)
- [Container Forensics (Docker)](#container-forensics-docker)
- [Cloud Storage Forensics (AWS S3 / GCP / Azure)](#cloud-storage-forensics-aws-s3--gcp--azure)
- [BSON (Binary JSON) Format Reconstruction (IceCTF 2016)](#bson-binary-json-format-reconstruction-icectf-2016)
- [TrueCrypt / VeraCrypt Volume Mounting (GreHack CTF 2016)](#truecrypt--veracrypt-volume-mounting-grehack-ctf-2016)
- [Volatility mftparser Offset-Based Deleted File Recovery (BSides Delhi 2018)](#volatility-mftparser-offset-based-deleted-file-recovery-bsides-delhi-2018)
- [Brotli Blob Detection via ASCII-Art Signature (ASIS Finals 2018)](#brotli-blob-detection-via-ascii-art-signature-asis-finals-2018)
- [corkami/pocs MD5 PDF Collision Generation (35C3 2018)](#corkamipocs-md5-pdf-collision-generation-35c3-2018)
- [See Also](#see-also)

---

## Memory Forensics (Volatility 3)

```bash
vol -f memory.dmp windows.info
vol -f memory.dmp windows.pslist
vol -f memory.dmp windows.cmdline
vol -f memory.dmp windows.netscan
vol -f memory.dmp windows.filescan
vol -f memory.dmp windows.dumpfiles --physaddr <addr>
vol -f memory.dmp windows.mftscan | grep flag
```

**Common plugins:**
- `windows.pslist` / `windows.pstree` - Process listing
- `windows.cmdline` - Command line arguments
- `windows.netscan` - Network connections
- `windows.filescan` - File objects in memory
- `windows.dumpfiles` - Extract files by physical address
- `windows.mftscan` - MFT FILE objects in memory (timestamps, filenames). Note: `mftparser` was Volatility 2 only; Vol3 uses `mftscan`

---

## Disk Image Analysis

```bash
# Mount read-only
sudo mount -o loop,ro image.dd /mnt/evidence

# Autopsy / Sleuth Kit
fls -r image.dd              # List files recursively
icat image.dd <inode>        # Extract file by inode

# Carving deleted files
photorec image.dd
foremost -i image.dd
```

---

## VM Forensics (OVA/VMDK)

```bash
# OVA = TAR archive containing VMDK + OVF
tar -xvf machine.ova

# 7z reads VMDK directly (no mount needed)
7z l disk.vmdk | head -100
7z x disk.vmdk -oextracted "Windows/System32/config/SAM" -r
```

**Key files to extract from VM images:**
- `Windows/System32/config/SAM` - Password hashes
- `Windows/System32/config/SYSTEM` - Boot key
- `Windows/System32/config/SOFTWARE` - Installed software
- `Users/*/NTUSER.DAT` - User registry
- `Users/*/AppData/` - Browser data, credentials

---

## VMware Snapshot Forensics

**Converting VMware snapshots to memory dumps:**
```bash
# .vmss (suspended state) + .vmem (memory) → memory.dmp
vmss2core -W path/to/snapshot.vmss path/to/snapshot.vmem
# Output: memory.dmp (analyzable with Volatility/MemprocFS)
```

**Malware hunting in snapshots (Armorless):**
1. Check Amcache for executed binaries near encryption timestamp
2. Look for deceptive names (Unicode lookalikes: `ṙ` instead of `r`)
3. Dump suspicious executables from memory
4. If PyInstaller-packed: `pyinstxtractor` → decompile `.pyc`
5. If PyArmor-protected: use PyArmor-Unpacker

**Ransomware key recovery via MFT:**
- Even if original files deleted, MFT preserves modification timestamps
- Seed-based encryption: recover mtime → derive key
```bash
vol -f memory.dmp windows.mftscan | grep flag
# mtime as Unix epoch → seed for PRNG → derive encryption key
```

---

## GIMP Raw Memory Dump Visual Inspection (INShAck 2018)

**Pattern:** When Volatility fails or profiles don't match, open raw memory dumps directly in GIMP as raw image data. Scroll through memory while adjusting image width to find previously-displayed images rendered as pixel data.

**Steps:**
1. Open `.dmp` file in GIMP: File > Open, set image type to "Raw image data"
2. Set pixel format to RGB, width to ~1920 (monitor resolution)
3. Scroll through the file offset while adjusting width with arrow keys
4. Previously-displayed images (desktop, browser content) become visible when width matches the original stride

```bash
# Alternative: use Python + PIL to scan memory as pixel data
python3 -c "
from PIL import Image
import numpy as np

with open('memory.dmp', 'rb') as f:
    data = f.read()

# Try common display widths: 1920, 1366, 1280, 1024
for width in [1920, 1366, 1280, 1024]:
    stride = width * 3  # RGB = 3 bytes per pixel
    # Sample at various offsets through the dump
    for offset in range(0, len(data) - stride * 100, stride * 500):
        chunk = data[offset:offset + stride * 100]
        if len(chunk) == stride * 100:
            img = Image.frombytes('RGB', (width, 100), chunk)
            # Check if image has meaningful content (not all zeros/noise)
            arr = np.array(img)
            if 10 < arr.mean() < 245 and arr.std() > 20:
                img.save(f'frame_{width}_{offset}.png')
                print(f'Potential image at offset {offset}, width {width}')
"
```

**Key insight:** Raw memory dumps contain framebuffer data that was displayed on screen. GIMP can render arbitrary binary data as pixels. When the image width matches the original display stride, screenshots of the user's desktop become visible without any forensics tools, profiles, or decryption.

---

## Coredump Analysis

```bash
gdb -c core.dump
(gdb) info registers
(gdb) x/100x $rsp
(gdb) find 0x0, 0xffffffff, "flag"
```

---

## Windows KAPE Triage Analysis (UTCTF 2026)

**Pattern (Landfall, Sherlockk, Cold Workspace):** KAPE (Kroll Artifact Parser and Extractor) triage collection ZIP containing Windows forensic artifacts. Multiple challenges reference the same triage dataset.

**KAPE triage structure:**
```text
Modified_KAPE_Triage_Files/
├── C/
│   ├── Users/<username>/
│   │   ├── AppData/Local/Microsoft/Windows/PowerShell/PSReadLine/
│   │   │   └── ConsoleHost_history.txt    # PowerShell command history
│   │   ├── NTUSER.DAT                     # User registry hive
│   │   └── AppData/Roaming/Microsoft/Windows/Recent/  # Recent files
│   ├── Windows/
│   │   ├── System32/config/
│   │   │   ├── SAM          # Password hashes
│   │   │   ├── SYSTEM       # System config + boot key
│   │   │   └── SOFTWARE     # Installed software
│   │   └── appcompat/Programs/
│   │       └── Amcache.hve  # Execution history with SHA-1 hashes
│   └── $MFT                 # Master File Table
└── ...
```

**High-value artifacts:**

1. **PowerShell history** — reveals attacker commands:
```bash
cat "C/Users/*/AppData/Local/Microsoft/Windows/PowerShell/PSReadLine/ConsoleHost_history.txt"
# Look for: credential access, lateral movement, data staging
```

2. **Amcache** — executed programs with timestamps and hashes:
```bash
# Parse with Eric Zimmerman's AmcacheParser or regipy
python3 -c "
from regipy.registry import RegistryHive
reg = RegistryHive('C/Windows/appcompat/Programs/Amcache.hve')
for entry in reg.recurse_subkeys(as_json=True):
    print(entry)
" | grep -i "flag\|suspicious\|malware"
```

3. **MFT resident data** — small files stored directly in MFT records:
```python
# Parse MFT for resident file data (files < ~700 bytes stored inline)
# Use analyzeMFT or python-ntfs
import struct

with open('$MFT', 'rb') as f:
    mft_data = f.read()

# Search for flag patterns in raw MFT data
import re
flags = re.findall(rb'utflag\{[^}]+\}', mft_data)
for flag in flags:
    print(f"Found: {flag.decode()}")
```

4. **Environment variables from memory dumps** (Cold Workspace pattern):
```bash
# Small .dmp files may be minidumps with environment variable blocks
strings -a cold-workspace.dmp | grep -i "flag\|password\|key\|secret"
# Environment variables survive in process memory snapshots
```

**Challenge patterns from UTCTF 2026:**
- **Landfall:** Flag hidden in PowerShell history or Amcache execution records
- **Sherlockk:** Correlate Amcache entries with MFT timestamps to identify malicious activity
- **Cold Workspace:** Flag in environment variables extracted from memory dump
- **Checkpoint A/B:** Multi-part investigation using combined artifacts

**Key insight:** KAPE triage ZIPs contain pre-collected forensic artifacts — no need for full disk imaging. Start with PowerShell history (fastest wins) → Amcache (execution timeline) → MFT (resident data for small files) → registry hives (persistence, credentials).

---

## PowerShell Ransomware Analysis

**Pattern (Email From Krampus):** PowerShell memory dump + network capture.

**Analysis workflow:**
1. Extract script blocks from minidump:
```bash
python power_dump.py powershell.DMP
# Or: strings powershell.DMP | grep -A5 "function\|Invoke-"
```

2. Identify encryption (typically AES-CBC with SHA-256 key derivation)

3. Extract encrypted attachment from PCAP:
```bash
# Filter SMTP traffic in Wireshark
# Export attachment, base64 decode
```

4. Find encryption key in memory dump:
```bash
# Key often generated with Get-Random, regex search:
strings powershell.DMP | grep -E '^[A-Za-z0-9]{24}$' | sort | head
```

5. Find archive password similarly, decrypt layers

---

## Android Forensics

```bash
# Extract APK from device
adb pull /data/app/com.target.app/base.apk

# Analyze APK contents
apktool d base.apk -o decompiled/
# Check: AndroidManifest.xml, res/values/strings.xml, shared_prefs/

# Extract data from Android backup
adb backup -apk -shared -all -f backup.ab
java -jar abe.jar unpack backup.ab backup.tar
tar xf backup.tar

# SQLite databases (contacts, messages, browser history)
sqlite3 /data/data/com.android.providers.contacts/databases/contacts2.db ".tables"
sqlite3 /data/data/com.android.providers.telephony/databases/mmssms.db "SELECT * FROM sms"

# Parse Android filesystem image
mkdir android_mount && mount -o ro android_image.img android_mount/
# Key locations:
# /data/data/<app>/databases/     — app SQLite databases
# /data/data/<app>/shared_prefs/  — app preferences (XML)
# /data/system/packages.xml       — installed packages
# /data/misc/wifi/wpa_supplicant.conf — saved WiFi passwords
```

**Key insight:** Android stores app data in `/data/data/<package>/` with SQLite databases and XML shared preferences. `adb backup` captures the full app state. For CTFs, check `shared_prefs/` for hardcoded secrets and `databases/` for flags.

---

## Container Forensics (Docker)

```bash
# Export Docker image layers
docker save IMAGE:TAG -o image.tar
tar xf image.tar
# Each layer is a directory with layer.tar containing filesystem changes
# Check: layer.tar files for added/modified files, deleted files (.wh.* whiteout)

# Inspect image history for build commands (may contain secrets)
docker history IMAGE:TAG --no-trunc
# Shows every Dockerfile instruction including ARGs and ENV values

# Extract filesystem without running the container
docker create --name extract IMAGE:TAG
docker export extract -o container_fs.tar
docker rm extract

# Analyze with dive (layer-by-layer diff viewer)
dive IMAGE:TAG

# Common forensic targets in container images:
# /app/.env, /app/config/* — application secrets
# /root/.bash_history     — build-time commands
# /etc/shadow             — leaked credentials
# Deleted files visible in earlier layers even if removed in later ones
```

**Key insight:** Docker images are layered — a file deleted in a later layer still exists in the earlier layer's tar. Use `docker history --no-trunc` to see full Dockerfile commands including secrets passed via `ARG` or `ENV`. The `dive` tool visualizes layer diffs interactively.

---

## Cloud Storage Forensics (AWS S3 / GCP / Azure)

```bash
# Enumerate public S3 buckets
aws s3 l
... [truncated]

## Source: Salman0x01-ctf-ai-agent-skills/instructions/forensics-dfir/disk-image-analysis.md

---
name: disk-image-analysis
category: forensics-dfir
triggers: ["disk image", "E01", "dd image", "raw image", "autopsy", "sleuthkit", "MFT", "$MFT", "deleted file recovery", "registry hive", "browser history", "filesystem timeline", "NTFS", "shellbags", "prefetch", "amcache"]
tools: ["ewfmount", "mount", "affuse", "The Sleuth Kit (mmls/fls/icat/tsk_recover)", "autopsy", "MFTECmd", "RECmd", "EvtxECmd", "PECmd", "AmcacheParser", "ShellBags Explorer", "log2timeline/plaso", "regripper", "bulk_extractor"]
priority: high
description: Mount and dissect Windows/Linux disk images - build a filesystem timeline, recover deleted files, and mine registry, browser, and execution artifacts for the investigative answer.
---

# Disk Image Analysis

## Trigger context

Confirmed by `forensics-triage.md`: an `.E01`/`.Ex01` (EWF), a `.dd`/`.raw`/`.img`
(raw), a `.vmdk`/`.vhdx`, or a mounted volume. Asks look like: "recover the
deleted file", "what was downloaded", "when was the malware installed",
"reconstruct user activity", "find the flag hidden in unallocated space". This is
the dead-box branch; pair with `windows-event-logs.md` for the logs living on it.

## Objective

Turn a static block device into an answerable timeline: what files existed
(including deleted), what executed, what the user did, and what the attacker
touched - anchored to timestamps and to specific artifacts (`$MFT`, registry,
browser DBs, prefetch/amcache).

## Methodology (decision tree)

```
1. IMAGE PREP   verify hash; E01 -> ewfmount to a raw view; note segments.
2. PARTITIONS   mmls (partition table) -> pick offset -> fsstat (fs type/details).
3. MOUNT RO     loop-mount read-only,noexec at the sector offset, OR work
                offset-based with TSK/Autopsy (no mount needed).
4. TRIAGE       KAPE/Autopsy ingest, OR targeted artifact pull:
                  $MFT, $LogFile, $UsnJrnl, registry hives, Event logs,
                  prefetch, amcache, browser profiles, $Recycle.Bin.
5. TIMELINE     MFTECmd ($MFT) + plaso super-timeline -> single chronology.
6. DELETED      fls -rd (deleted names) -> icat by inode, OR tsk_recover,
                OR photorec/foremost carving on unallocated.
7. REGISTRY     RECmd/regripper: Run keys, UserAssist, ShellBags, USB, timezone,
                RecentDocs, typed paths, services, network.
8. EXECUTION    PECmd (prefetch), AmcacheParser (amcache.hve), SrumECmd (SRUM),
                AppCompatCache/Shimcache.
9. USER/WEB     browser history/downloads/cookies (SQLite), LNK/JumpLists,
                Recent, mailboxes.
10. ANSWER      pivot every finding onto the timeline; tie file->execution->user.
```

## Commands & payloads

```bash
# --- 1-3. Mount --------------------------------------------------------------
sha256sum disk.E01
ewfmount disk.E01 /mnt/ewf            # exposes /mnt/ewf/ewf1 as a raw device
mmls /mnt/ewf/ewf1                    # partition table; note the Start sector
fsstat -o 2048 /mnt/ewf/ewf1         # filesystem details at that offset
# byte offset = start_sector * 512 (mmls sectors are 512B here => 2048*512)
mount -o ro,loop,noexec,offset=$((2048*512)) /mnt/ewf/ewf1 /mnt/disk
# raw dd instead of E01:
affuse disk.dd /mnt/aff   # or just loop-mount the .dd directly

# --- 5/6. Sleuth Kit timeline + deleted files --------------------------------
fls -r -o 2048 /mnt/ewf/ewf1                  # recursive listing; * marks deleted
fls -rd -o 2048 /mnt/ewf/ewf1                 # deleted entries only
icat -o 2048 /mnt/ewf/ewf1 <inode> > recovered.bin
tsk_recover -a -o 2048 /mnt/ewf/ewf1 ./recovered/   # bulk recover allocated+unalloc
# Super timeline (bodyfile -> mactime):
fls -r -m C: -o 2048 /mnt/ewf/ewf1 > body.txt
mactime -b body.txt -d > timeline.csv

# --- Eric Zimmerman tools (Windows; run on the mounted files) ----------------
MFTECmd.exe -f "E:\$MFT" --csv out --csvf mft.csv          # full $MFT
MFTECmd.exe -f "E:\$Extend\$UsnJrnl:$J" --csv out          # USN journal (renames/deletes)
PECmd.exe -d "E:\Windows\Prefetch" --csv out               # what executed + run counts
AmcacheParser.exe -f "E:\Windows\appcompat\Programs\Amcache.hve" --csv out
AppCompatCacheParser.exe -f "E:\...\SYSTEM" --csv out       # Shimcache
SrumECmd.exe -f "E:\Windows\System32\sru\SRUDB.dat" --csv out
EvtxECmd.exe -d "E:\Windows\System32\winevt\Logs" --csv out # -> see windows-event-logs.md
RECmd.exe --bn BatchExamples\Kroll_Batch.reb -d "E:\Windows\System32\config" --csv out
SBECmd.exe -d "E:\Users\bob\..." --csv out                 # ShellBags (folder access)

# --- 7. Registry (Linux, regripper) ------------------------------------------
rip.pl -r /mnt/disk/Windows/System32/config/SOFTWARE -p run
rip.pl -r /mnt/disk/Windows/System32/config/SYSTEM   -p usbstor
rip.pl -r /mnt/disk/Users/bob/NTUSER.DAT -p userassist
# Key registry answers:
#  SYSTEM\CurrentControlSet\Control\ComputerName        -> hostname
#  SYSTEM ...\Control\TimeZoneInformation               -> local time offset
#  SYSTEM ...\Enum\USBSTOR                               -> USB devices
#  SOFTWARE ...\CurrentVersion\Run / RunOnce             -> persistence
#  NTUSER.DAT\...\Explorer\UserAssist                    -> GUI program execution
#  NTUSER.DAT\...\Explorer\RecentDocs / TypedPaths       -> user activity

# --- 9. Browser & user artifacts ---------------------------------------------
sqlite3 /mnt/disk/Users/bob/AppData/.../History \
  "SELECT datetime(last_visit_time/1000000-11644473600,'unixepoch'),url FROM urls ORDER BY 1 DESC LIMIT 50;"
sqlite3 .../History "SELECT target_path,tab_url FROM downloads;"
# Firefox: places.sqlite (moz_places), Chrome/Edge: History (urls, downloads)

# --- Full auto super-timeline (plaso) ----------------------------------------
log2timeline.py --storage-file plaso.db disk.E01
psort.py -o l2tcsv -w super_timeline.csv plaso.db
# then load super_timeline.csv into Timeline Explorer and filter by column
```

## Branching logic

- **E01 vs raw**: E01 needs `ewfmount`/Arsenal Image Mounter first; raw `.dd`
  mounts directly. Always mount `ro,noexec`.
- **Encrypted volume (BitLocker)**: look for the recovery key in another
  artifact/memory image; mount with `dislocker` before proceeding.
- **Question = a deleted file** → `fls -rd` → `icat` by inode; if the MFT record
  is gone, carve unallocated with photorec/foremost.
- **Question = "what ran"** → prefetch (PECmd) + amcache + shimcache + SRUM;
  cross-check the three, they cover different execution evidence.
- **Question = "what the user did"** → UserAssist + ShellBags + RecentDocs +
  LNK/JumpLists + browser DBs.
- **Question = "when installed / infected"** → `$MFT` `$SI` vs `$FN` timestamps
  (mismatch = timestomping) + USN journal + amcache first-seen.
- **Linux image** → mount ext4, then bash_history, /var/log, cron, systemd
  units, authorized_keys, /etc/passwd; route logs to `log-analysis-sherlock.md`.

## Common pitfalls

- Mounting read-write and mutating evidence - always `ro,noexec`, work on a copy.
- Miscomputing the byte offset (mmls gives *sectors*; multiply by sector size).
- Trusting `$STANDARD_INFORMATION` times alone - attackers timestomp them;
  `$FILE_NAME` times are harder to forge, so compare both in MFTECmd output.
- Ignoring the USN journal and `$LogFile` - they retain deletes/renames the MFT
  no longer shows.
- Chrome/WebKit timestamps are microseconds since 1601, not Unix; convert
  (`/1000000 - 11644473600`). FILETIME everywhere on Windows.
- Reading a live/locked hive - copy hives out first (or use VSS/`ese`-aware tools).
- Skipping Volume Shadow Copies: older versions of a file live in VSS snapshots.

## Proof / verification

- Anchor every claim to a specific artifact + timestamp (e.g. "amcache first-seen
  2024-03-11T02:14Z; prefetch run count 3; MFT `$SI` created same minute").
- Recovered files: verify magic/hash and that they open; re-triage them.
- Cross-validate execution across prefetch + amcache + shimcache before asserting.
- Keep the source image hash; note the mount offset so the analysis reproduces.

## Cross-references

- `forensics-triage.md` - image identification and initial carving.
- `windows-event-logs.md` - EVTX pulled from `Windows\System32\winevt\Logs`.
- `memory-volatility.md` - analysing `hiberfil.sys`/`pagefile.sys`/`MEMORY.DMP`.
- `log-analysis-sherlock.md` - merging disk artifacts into one incident timeline.

## Credible sources

- The Sleuth Kit docs: https://sleuthkit.org/sleuthkit/docs.php
- Autopsy: https://www.autopsy.com/
- Eric Zimmerman's tools: https://ericzimmerman.github.io/
- MFTECmd guide (SANS): https://www.sans.org/tools/mftecmd/
- Plaso / log2timeline: https://plaso.readthedocs.io/en/latest/
- RegRipper: https://github.com/keydet89/RegRipper3.0
- libewf / ewfmount: https://github.com/libyal/libewf
- HackTricks partitions/file-systems: https://book.hacktricks.wiki/en/generic-methodologies-and-resources/basic-forensic-methodology/partitions-file-systems-carving/index.html
- SANS Windows forensic analysis poster: https://www.sans.org/posters/windows-forensic-analysis/

## Source: Salman0x01-ctf-ai-agent-skills/instructions/forensics-dfir/forensics-triage.md

---
name: forensics-triage
category: forensics-dfir
triggers: ["forensics", "unknown file", "artifact identification", "file carving", "binwalk", "foremost", "exiftool", "steganography", "what kind of file is this", "triage", "hex dump", "magic bytes"]
tools: ["file", "binwalk", "foremost", "scalpel", "photorec", "exiftool", "strings", "xxd", "hexdump", "7z", "trid", "bulk_extractor", "yara", "ssdeep", "python-magic"]
priority: high
description: First-contact routing layer for any forensics artifact - identify the container type, extract embedded data, and dispatch to the correct specialist methodology (memory / disk / pcap / logs).
---

# Forensics Triage & Artifact Routing

## Trigger context

Use this file **first** whenever a forensics or DFIR challenge hands you an opaque
artifact: `evidence.bin`, `dump.raw`, `challenge.zip`, `image.jpg`, `capture`,
`suspicious.doc`, an unnamed blob, or a HackTheBox Sherlock archive. It is the
dispatcher: it answers "what am I holding?" and then hands off to the correct
deep-dive methodology file. Do not start Volatility or Wireshark until this file
has confirmed the artifact class.

## Objective

1. Positively identify the artifact type from content, never from the extension.
2. Recover everything nested inside it (appended archives, carved files, metadata).
3. Route to the correct specialist file with a one-line justification.
4. Produce a hash-anchored evidence inventory so later findings are reproducible.

## Methodology (decision tree)

```
artifact
├── Step 0: hash + size + `file` + first 64 bytes hexdump   (ALWAYS)
│
├── magic = archive (PK.., Rar!, 7z¼¯', ustar, \x1f\x8b)
│      └── extract recursively; watch for nested/password-protected layers
│          → password? try: filename, "infected", README, challenge prompt
│
├── magic = image/audio/video (JPEG FFD8FF, PNG 89504E47, GIF, RIFF, ID3)
│      └── exiftool → strings → binwalk → stego path
│          (steghide/zsteg/stegsolve/LSB) - see crypto/stego notes
│
├── magic = ELF / PE / Mach-O
│      └── this is reverse engineering, not forensics → route to RE methodology
│
├── magic = PDF / OLE2 (D0CF11E0) / OOXML (PK with word/, xl/)
│      └── maldoc path: oledump.py, olevba, pdfid/pdf-parser, extract macros/IOCs
│
├── magic = pcap (D4C3B2A1 / A1B2C3D4) or pcapng (0A0D0D0A)
│      └── → pcap-network-forensics.md
│
├── magic = EVTX ("ElfFile\x00") or .evtx/.evt extension
│      └── → windows-event-logs.md
│
├── size is a round multiple of RAM (512MB/1GB/2GB/4GB/8GB), `file` says "data",
│   strings show "PAGEDU64"/"KDBG"/"Pagefile"/kernel paths, or extension
│   .raw/.mem/.vmem/.dmp/.lime/.crash
│      └── → memory-volatility.md
│
├── magic = EWF ("EVF\x09\x0d\x0a\xff\x00") / .E01, or raw with MBR 55AA @0x1FE,
│   or GPT "EFI PART" @0x200, or NTFS/FAT/EXT superblock
│      └── → disk-image-analysis.md
│
├── plain text: JSON/CSV/syslog/IIS/Apache/Zeek/Sysmon-JSON/Sherlock bundles
│      └── → log-analysis-sherlock.md (and soc-alert-triage.md if alert context)
│
└── none of the above / entropy ~7.99
       └── encrypted or compressed blob: carve, brute the wrapper, check for
           XOR/base64 layering, then re-run Step 0 on the recovered output
```

**Recursion rule:** every time you extract something, restart at Step 0 on the
output. CTF forensics artifacts are usually 2-4 layers deep.

## Commands & payloads

```bash
# --- Step 0: always run this block first -------------------------------------
sha256sum evidence.bin && ls -l evidence.bin
file evidence.bin
xxd evidence.bin | head -n 8          # confirm magic bytes by eye
trid evidence.bin                     # probabilistic type ID when `file` fails
python3 -c "import math,collections,sys;d=open(sys.argv[1],'rb').read();\
c=collections.Counter(d);print(round(-sum(v/len(d)*math.log2(v/len(d)) for v in c.values()),3))" evidence.bin
# entropy > 7.9 => encrypted/compressed; ~5-6 => text/executable

# --- Strings triage (fast flag / IOC sweep) ----------------------------------
strings -n 8 evidence.bin | head -n 200
strings -e l evidence.bin | grep -Ei 'flag|htb|ctf\{|password|BEGIN .*PRIVATE'
strings -a evidence.bin | grep -Eo '([0-9]{1,3}\.){3}[0-9]{1,3}' | sort -u
strings -a evidence.bin | grep -Eio 'https?://[a-z0-9./?=_%:-]{6,}' | sort -u

# --- Embedded / appended data ------------------------------------------------
binwalk evidence.bin                     # signature scan
binwalk -e --dd='.*' evidence.bin        # extract everything it recognises
binwalk -Me evidence.bin                 # recursive matryoshka extraction
7z l evidence.bin && 7z x evidence.bin -o_out   # 7z reads more formats than unzip

# --- Carving unallocated / raw blobs -----------------------------------------
foremost -t all -i evidence.bin -o carved_out
scalpel -c /etc/scalpel/scalpel.conf -o scalpel_out evidence.bin
photorec evidence.bin                    # interactive, best recall on disk images
bulk_extractor -o bulk_out evidence.bin  # emails, URLs, CCNs, PII, AES keys

# --- Metadata ----------------------------------------------------------------
exiftool -a -u -g1 photo.jpg             # all tags, unknown tags, grouped
exiftool -ee -a suspicious.pdf           # extract embedded/duplicate blocks
exiftool -Comment -UserComment -GPS* *.jpg
mediainfo video.mp4

# --- Office / PDF maldocs -----------------------------------------------------
oledump.py suspicious.doc                # list streams; A/M marks macro streams
oledump.py -s 8 -v suspicious.doc        # decompress VBA stream 8
olevba --decode suspicious.docm
pdfid.py doc.pdf                         # /JS /OpenAction /Launch /EmbeddedFile
pdf-parser.py --object 12 --filter doc.pdf

# --- Archive password recovery (last resort, wordlist first) ------------------
zip2john locked.zip > hash.txt && john --wordlist=rockyou.txt hash.txt
7z2john locked.7z  > hash.txt && john --wordlist=rockyou.txt hash.txt

# --- Similarity / known-bad ---------------------------------------------------
ssdeep -b evidence.bin
yara -r rules/malware_index.yar evidence.bin
```

## Branching logic

| Observation | Branch to |
|---|---|
| `file` = "pcap capture file" / pcapng | `pcap-network-forensics.md` |
| Strings contain `\SystemRoot\System32`, `KDBG`, `PsActiveProcessHead`, size ≈ RAM | `memory-volatility.md` |
| `EVF`/`E01`, MBR `55 AA`, `EFI PART`, NTFS `$MFT` | `disk-image-analysis.md` |
| `ElfFile` magic / `.evtx` | `windows-event-logs.md` |
| Directory of mixed logs (Sysmon JSON, IIS, EDR CSV) | `log-analysis-sherlock.md` |
| Single alert + IOC list to judge | `soc-alert-triage.md` |
| Broad "find evil in this dataset" with no alert | `threat-hunting-detection.md` |
| PE/ELF with packed sections | reverse-engineering methodology |
| Image/audio with clean metadata but odd size | steganography methodology |

Ambiguity rule: if two branches are plausible (e.g. a hibernation file inside a
disk image), take the **disk** branch first to extract, then run the **memory**
branch on the extracted `hiberfil.sys` / `pagefile.sys` / `MEMORY.DMP`.

## Common pitfalls

- Trusting the extension. Challenge authors rename `.jpg` onto a pcap constantly.
- Running `unzip` and stopping: `unzip` ignores data appended after the central
  directory; `binwalk -Me` and `7z` do not.
- Forgetting `strings -e l` (UTF-16LE). Windows artifacts store most useful
  strings wide, and plain `strings` misses them entirely.
- Carving into the same directory as the source, then re-carving your own output
  in an infinite loop. Always `-o` to a fresh directory.
- Ignoring slack/trailing bytes: check `ls -l` against the parsed structure size.
- Overwriting evidence in place. Work on a copy; keep the original hash.
- Treating high entropy as "nothing here" - it usually means one more layer.
- Skipping `exiftool` on non-images: it parses PDFs, Office docs, and videos too.

## Proof / verification

- Record `sha256` of the original artifact and of every extracted child.
- Every claim about type must cite the magic bytes you saw, not `file` alone.
- After carving, re-run `file` on each carved object; discard zero-byte and
  obviously false-positive carves before reporting.
- The final answer must name the routing decision explicitly:
  "artifact = Windows raw memory image (KDBG present at offset X) → Volatility 3".

## Cross-references

- `memory-volatility.md` - RAM images, injected code, credential recovery.
- `disk-image-analysis.md` - E01/dd mounting, `$MFT`, deleted-file recovery.
- `pcap-network-forensics.md` - packet captures, file/credential extraction.
- `windows-event-logs.md` - EVTX parsing and Event ID semantics.
- `log-analysis-sherlock.md` - multi-source timeline building.
- `soc-alert-triage.md` - when the artifact arrives attached to an alert.

## Credible sources

- Volatility 3 documentation: https://volatility3.readthedocs.io/en/latest/
- binwalk: https://github.com/ReFirmLabs/binwalk
- ExifTool: https://exiftool.org/
- foremost man page: https://linux.die.net/man/1/foremost
- bulk_extractor: https://github.com/simsong/bulk_extractor
- Didier Stevens oledump/pdf-parser: https://blog.didierstevens.com/programs/oledump-py/
- HackTricks forensics methodology: https://book.hacktricks.wiki/en/forensics/basic-forensic-methodology/index.html
- SANS DFIR cheat sheets: https://www.sans.org/posters/?focus-area=digital-forensics
- File signature (magic byte) table: https://en.wikipedia.org/wiki/List_of_file_signatures

## Source: Salman0x01-ctf-ai-agent-skills/instructions/forensics-dfir/log-analysis-sherlock.md

---
name: log-analysis-sherlock
category: forensics-dfir
triggers: ["sherlock", "HackTheBox sherlock", "DFIR investigation", "incident timeline", "who what when how", "pivot on IOC", "correlate logs", "artifact bundle", "investigation questions", "blue team investigation"]
tools: ["Timeline Explorer", "chainsaw", "hayabusa", "EvtxECmd", "MFTECmd", "jq", "grep/ripgrep", "csvkit", "plaso/psort", "Splunk", "Elastic/Kibana", "python/pandas"]
priority: high
description: End-to-end DFIR investigation workflow for HackTheBox Sherlocks and incident bundles - build one timeline across mixed artifacts, answer the who/what/when/where/how, and pivot on IOCs to reconstruct the full attack chain.
---

# Log Analysis & DFIR Investigation (Sherlock methodology)

## Trigger context

You are handed an investigation bundle, not a single artifact: a HackTheBox
"Sherlock" zip, or an incident package mixing EVTX, Sysmon, MFT/registry exports,
PowerShell logs, IIS/Apache/nginx access logs, EDR CSVs, pcap, and firewall/proxy
logs - plus a list of scenario questions ("What was the attacker's source IP?",
"What was the first command executed?", "What time was persistence established?").
This file is the orchestration layer that drives the specialist files and turns
scattered evidence into one answer set.

## Objective

Reconstruct the incident as a single UTC-ordered timeline and answer, with
evidence, the investigative questions:
- **Who** (account, source host/IP, actor)
- **What** (tools, commands, files, malware)
- **When** (initial access → actions on objective, per event)
- **Where** (which hosts, which pivots)
- **How** (technique per step, mapped to MITRE ATT&CK)

## Methodology (decision tree)

```
0. READ THE PROMPT   Let the Sherlock questions define scope; note the flag
                     format each answer wants (IP, ISO8601 UTC, filename, hash).
1. INVENTORY         List every artifact; route each via forensics-triage.md.
                     Record source host + timezone for each log.
2. NORMALISE         Parse each source to CSV/JSONL with a common UTC timestamp
                     column (EvtxECmd, MFTECmd, chainsaw, hayabusa, jq).
3. ANCHOR            Find a fixed point (the alert time, first 4625 burst, the
                     malware drop). Everything is measured relative to it.
4. TIMELINE          Merge normalised rows into ONE super-timeline; sort by UTC.
5. PIVOT ON IOCs     Take each IOC (IP, user, host, hash, filename, PID, domain)
                     and sweep ALL sources for it; every hit is a new lead + IOC.
6. RECONSTRUCT CHAIN Order findings along the kill chain:
                     Initial Access -> Execution -> Persistence -> PrivEsc ->
                     Defense Evasion -> Cred Access -> Discovery -> Lateral ->
                     Collection -> C2 -> Exfil -> Impact.
7. ANSWER            Map each Sherlock question to its evidence row(s); format
                     exactly as asked.
8. VERIFY            Corroborate each key claim with >=2 independent sources.
```

## Commands & payloads

```bash
BUNDLE=./sherlock_artifacts

# --- 1/2. Normalise each source to a common timeline -------------------------
# Windows event logs -> CSV
EvtxECmd.exe -d "$BUNDLE/evtx" --csv out --csvf evtx.csv
hayabusa csv-timeline -d "$BUNDLE/evtx" -o hayabusa.csv --RFC-3339 -p standard
chainsaw hunt "$BUNDLE/evtx" -s sigma/ --mapping mappings/sigma-event-logs-all.yml \
         --csv --output chainsaw_out
# Filesystem / execution
MFTECmd.exe -f "$BUNDLE/\$MFT" --csv out --csvf mft.csv
# Full super-timeline across everything plaso understands
log2timeline.py --storage-file plaso.db "$BUNDLE"
psort.py -o l2tcsv -w super_timeline.csv plaso.db

# --- Web/proxy/firewall access logs -----------------------------------------
# Top talkers, suspicious UA/URIs (adapt fields to the log format)
rg -N 'POST|cmd|whoami|\.php\?|union|\.\./' "$BUNDLE/web" | head
awk '{print $1}' "$BUNDLE/web/access.log" | sort | uniq -c | sort -rn | head   # top src IPs
# JSON logs (EDR/Sysmon-JSON/cloud):
jq -r 'select(.EventID==1) | [.UtcTime,.User,.Image,.CommandLine] | @tsv' events.json

# --- 5. IOC pivot sweep (run each confirmed IOC across ALL text sources) -----
IOC="10.10.14.7"
rg -n --no-heading "$IOC" "$BUNDLE" -g '!*.evtx'          # text logs
chainsaw search "$IOC" -i "$BUNDLE/evtx"                  # binary evtx
grep -rIi "attacker_user\|evil.exe\|<sha256>\|c2.example" "$BUNDLE"

# --- 4/7. Build & query the merged timeline ----------------------------------
# Concatenate normalised CSVs (align a Timestamp column) then load in
# Timeline Explorer; or query with pandas:
python3 - <<'PY'
import pandas as pd, glob
frames=[pd.read_csv(f, dtype=str) for f in glob.glob("out/*.csv")]
df=pd.concat(frames, ignore_index=True)
df['ts']=pd.to_datetime(df.filter(regex='(?i)time').iloc[:,0], utc=True, errors='coerce')
df=df.sort_values('ts')
print(df[(df.ts>='2024-03-11T02:00Z') & (df.ts<='2024-03-11T03:00Z')].to_string())
PY
```

## Branching logic

- **Question wants a source IP / initial access** → web logs (RCE/upload/SQLi
  patterns) + 4625 bursts + firewall; the first success after failures is it.
- **Question wants first command / execution** → Sysmon 1 / 4688 / PowerShell
  4104, ordered by UTC; watch for the parent that spawned the shell.
- **Question wants persistence time** → 7045/4697 (service), 4698 (task), Sysmon
  13 (Run key), new 4720 account - take the earliest.
- **Question wants lateral movement** → 4624 type 3/10 to a new host + service
  drop on target + Sysmon 3 network conn (see `windows-event-logs.md`).
- **Question wants exfil** → pcap volume/DNS tunnel + proxy bytes-out + archive
  creation (Sysmon 11 of a .zip/.rar) before the transfer.
- **A log is cleared (1102)** → mark the blind window; cover it from another
  source (memory, MFT, forwarded logs). State the gap explicitly.
- **Timezone mismatch between sources** → convert all to UTC before merging;
  never sort a mixed-tz timeline.

## Common pitfalls

- Answering from one log when the Sherlock rewards corroboration; single-source
  claims get contradicted by a later artifact.
- Timezone drift - the #1 cause of wrong "when" answers. Normalise to UTC once.
- Ignoring the requested answer format (Sherlocks are strict: ISO8601, exact
  filename casing, defanged vs plain). Re-read the question before submitting.
- Not re-pivoting: each new IOC (a hash, a filename, a PID) should be swept back
  across every source; investigations converge by iteration.
- Building the timeline in a spreadsheet with inconsistent timestamp formats -
  use Timeline Explorer or pandas with a parsed datetime.
- Chasing noise before anchoring - fix the anchor event first, then expand out.
- Forgetting the kill-chain gaps: if you have C2 but no initial access, keep
  digging; the story must be continuous.

## Proof / verification

- Every answer cites the artifact + exact record (Event ID/EventRecordID, log
  line number, MFT entry, pcap stream) and a UTC timestamp.
- Key pivots verified across >=2 independent sources (e.g. Sysmon 3 net conn +
  firewall log for the same C2 flow).
- The final narrative reads as an unbroken kill chain; note any evidence gaps and
  how you covered them.
- Re-answer each Sherlock question in its required format before submitting.

## Cross-references

- `forensics-triage.md` - route each artifact in the bundle to its parser.
- `windows-event-logs.md` - Event ID semantics behind the timeline rows.
- `memory-volatility.md` / `disk-image-analysis.md` - host-artifact deep dives.
- `pcap-network-forensics.md` - the network slice of the timeline.
- `soc-alert-triage.md` - if the bundle starts from a single alert.
- `threat-hunting-detection.md` - convert findings into reusable detections.

## Credible sources

- HackTheBox Sherlocks (official): https://www.hackthebox.com/blog/introducing-sherlocks
- SANS DFIR incident timeline / "Hunt Evil" posters: https://www.sans.org/posters/hunt-evil/
- Plaso / log2timeline: https://plaso.readthedocs.io/en/latest/
- Eric Zimmerman Timeline Explorer & tools: https://ericzimmerman.github.io/
- Chainsaw: https://github.com/WithSecureLabs/chainsaw
- Hayabusa: https://github.com/Yamato-Security/hayabusa
- MITRE ATT&CK (kill chain mapping): https://attack.mitre.org/
- The DFIR Report (real-world intrusion timelines): https://thedfirreport.com/

## Source: Salman0x01-ctf-ai-agent-skills/instructions/forensics-dfir/memory-volatility.md

---
name: memory-volatility
category: forensics-dfir
triggers: ["memory dump", "volatility", "volatility3", "RAM image", "vmem", "process injection", "malfind", "hashdump", "pslist", "netscan", "hiberfil", "MEMORY.DMP", "crash dump", "credential dump"]
tools: ["volatility3 (vol.py)", "volatility2", "strings", "yara", "bulk_extractor", "MemProcFS", "impacket-secretsdump", "hashcat", "john"]
priority: high
description: Volatility 3 driven RAM analysis - enumerate processes, hunt injected code and rogue network connections, dump processes/files, and recover credentials and flags from a Windows memory image.
---

# Memory Forensics with Volatility 3

## Trigger context

The artifact is a raw physical memory image (`.raw`, `.mem`, `.vmem`, `.dmp`,
`.lime`, `.crash`, `hiberfil.sys`, `MEMORY.DMP`) confirmed by `forensics-triage.md`.
Typical asks: "what process was malicious?", "find the injected shellcode",
"recover the password / flag from RAM", "what did the attacker run?", "what was
the C2 IP?". Volatility 3 is the default engine; drop to Volatility 2 only for
legacy/Linux profiles it still handles better.

## Objective

Reconstruct the live-system state frozen in the image: running/hidden processes,
their command lines and parents, network connections, injected regions, loaded
drivers, and on-disk/in-RAM secrets - and extract the specific artifact the
challenge wants (flag string, credential, dropped binary, C2 address).

## Methodology (decision tree)

```
1. IDENTIFY   windows.info  (build, arch, KdVersionBlock) - Vol3 auto-detects,
              no manual profile. If it errors: wrong OS family or truncated image.
2. PROCESSES  windows.pslist -> windows.pstree (parentage) -> windows.psscan
              (unlinked/hidden) -> diff pslist vs psscan for rootkit hiding.
3. WHAT RAN   windows.cmdline, windows.consoles, windows.cmdscan, windows.envars
4. NETWORK    windows.netscan (and netstat) -> foreign IPs, listeners, C2.
5. INJECTION  windows.malware.malfind -> MZ / PAGE_EXECUTE_READWRITE / 0x90 sleds.
              windows.malware.ldrmodules (unlinked DLLs),
              windows.malware.hollowprocesses / processghosting.
6. PERSIST    windows.registry.printkey (Run keys), windows.svcscan,
              windows.registry.scheduled_tasks.
7. EXTRACT    windows.dumpfiles, windows.pslist --dump, windows.memmap --dump,
              windows.vadinfo/vaddump for a single region.
8. SECRETS    windows.hashdump, windows.registry.lsadump, windows.cachedump,
              then crack offline OR pass-the-hash.
9. CORRELATE  build a timeline; tie the rogue PID to its cmdline, its netconn,
              its injected VAD, and its persistence.
```

## Commands & payloads

```bash
# Vol3 install: pipx install volatility3   (invoke as `vol` or `python3 vol.py`)
IMG=memdump.raw

# --- 1. Identify -------------------------------------------------------------
vol -f $IMG windows.info                 # OS build/arch; confirms it's parseable
vol -f $IMG banners.Banners              # Linux/Mac: recover kernel banner for ISF

# --- 2. Processes ------------------------------------------------------------
vol -f $IMG windows.pslist
vol -f $IMG windows.pstree               # READ THIS FIRST - parentage reveals evil
vol -f $IMG windows.psscan               # pool scan; catches terminated/hidden
# Rogue signs: cmd/powershell child of a Word/Outlook/browser PID;
# svchost NOT parented by services.exe; lsass with a non-wininit parent;
# misspelled names (scvhost, lsass.exe from wrong path), PID reuse.

# --- 3. Execution evidence ---------------------------------------------------
vol -f $IMG windows.cmdline              # full command line per PID
vol -f $IMG windows.consoles            # console input/output buffers (attacker typing)
vol -f $IMG windows.cmdscan             # scanned command history
vol -f $IMG windows.envars --pid 1234

# --- 4. Network --------------------------------------------------------------
vol -f $IMG windows.netscan             # TCP/UDP endpoints, owning PID, state
vol -f $IMG windows.netstat
# Pivot: any ESTABLISHED to a public IP, or LISTENING on an odd high port,
# owned by an injected/suspicious PID = C2.

# --- 5. Injection / malware --------------------------------------------------
vol -f $IMG windows.malware.malfind     # (older builds: windows.malfind)
vol -f $IMG windows.malware.malfind --dump   # dump each suspicious VAD to file
vol -f $IMG windows.malware.ldrmodules  # DLLs missing from one of the 3 lists = injected
vol -f $IMG windows.malware.hollowprocesses
vol -f $IMG windows.dlllist --pid 1234
vol -f $IMG windows.vadinfo --pid 1234  # then vaddump a specific PAGE_EXECUTE_RW range
vol -f $IMG windows.malware.malfind --pid 1234 | grep -i 'MZ\|PAGE_EXEC'

# --- 6. Persistence ----------------------------------------------------------
vol -f $IMG windows.registry.hivelist
vol -f $IMG windows.registry.printkey --key "Software\Microsoft\Windows\CurrentVersion\Run"
vol -f $IMG windows.svcscan
vol -f $IMG windows.registry.scheduled_tasks

# --- 7. Extraction -----------------------------------------------------------
vol -f $IMG windows.dumpfiles --pid 1234                 # all mapped files for a PID
vol -f $IMG windows.dumpfiles --virtaddr 0xVADBASE       # one region
vol -f $IMG -o ./out windows.pslist --pid 1234 --dump    # dump the process image
vol -f $IMG -o ./out windows.memmap --pid 1234 --dump    # full process address space
vol -f $IMG windows.filescan | grep -i 'flag\|\.docx\|\.zip\|desktop'
vol -f $IMG windows.dumpfiles --physaddr 0xFILEOFFSET

# --- 8. Credentials ----------------------------------------------------------
vol -f $IMG windows.hashdump             # SAM NTLM hashes (user:rid:LM:NT)
vol -f $IMG windows.registry.lsadump      # LSA secrets (service creds, cached)
vol -f $IMG windows.registry.cachedump    # domain cached creds (mscash)
# Then offline:
hashcat -m 1000 nt_hashes.txt rockyou.txt         # NTLM
hashcat -m 2100 mscash2.txt   rockyou.txt         # DCC2 / domain cached
# lsass captured as a dump instead? -> impacket/pypykatz on the dumped lsass.exe

# --- 9. Flag / string sweep --------------------------------------------------
strings -e l $IMG | grep -Ei 'flag\{|htb\{|ctf\{'      # UTF-16LE first on Windows
strings     $IMG | grep -Ei 'flag\{|password='
vol -f $IMG windows.strings --strings-file wanted.txt  # map a string back to PID/offset
```

## Branching logic

- **`windows.info` errors / empty** → image truncated, wrong OS, or it is a
  hibernation/crash file needing conversion. For hiberfil.sys use a recent Vol3
  build (native support) or convert; for `MEMORY.DMP` Vol3 reads it directly.
- **Linux/macOS image** → you need a matching ISF symbol table. Recover the
  kernel banner with `banners.Banners`, build/download the ISF, then use
  `linux.*` / `mac.*` plugins (pslist, bash, check_creds, malfind).
- **pslist and psscan disagree** → a process is unlinked (DKOM hiding); trust
  psscan and investigate that PID hard.
- **malfind hits but process looks legit** → likely hollowing/injection into a
  trusted process; confirm with hollowprocesses + ldrmodules, then dump the VAD
  and analyse the shellcode/PE offline.
- **Need the dropped payload** → filescan to find it, dumpfiles by physaddr,
  then run `forensics-triage.md` Step 0 on the extracted file.
- **Creds recovered** → decide crack (hashcat) vs reuse (pass-the-hash) based on
  the challenge objective; a flag is usually the cracked plaintext.

## Common pitfalls

- Using a Vol2 profile mindset in Vol3 - there is no `--profile`; Vol3 auto-IDs.
- Plugin path drift: modern Vol3 nests malware plugins under `windows.malware.*`
  (e.g. `windows.malware.malfind`). If `windows.malfind` errors, try the
  `malware.` prefix and run `vol -f $IMG -h` to list what your build exposes.
- Reporting a PID as evil without its command line, parent, and a second
  corroborating signal (netconn or injected VAD).
- Forgetting UTF-16LE: Windows flags/passwords in RAM are usually wide chars.
- Dumping into the working dir without `-o`; outputs collide.
- Assuming netscan connections are live - they are residue; correlate with the
  owning PID's state and the process's other evidence.
- Cracking hashes you did not need when the objective was lateral movement.

## Proof / verification

- Chain the rogue PID end to end: `pstree` parentage + `cmdline` + `netscan`
  foreign IP + `malfind` injected region + persistence key.
- Hash every dumped process/file; verify a dumped PE has a valid MZ/PE header.
- Cross-check hashdump output against known accounts; a cracked password that
  logs in (or matches the flag format) is the verification.
- State the Vol3 version and exact plugin names used so the run reproduces.

## Cross-references

- `forensics-triage.md` - confirming the artifact is a memory image and routing.
- `disk-image-analysis.md` - for hiberfil.sys / pagefile.sys pulled from a disk.
- `windows-event-logs.md` - corroborate in-RAM activity with logged Event IDs.
- `log-analysis-sherlock.md` - fold memory findings into the incident timeline.

## Credible sources

- Volatility 3 documentation & plugin index: https://volatility3.readthedocs.io/en/latest/
- Volatility 3 Windows plugins list: https://volatility3.readthedocs.io/en/latest/volatility3.plugins.windows.html
- Volatility 3 GitHub: https://github.com/volatilityfoundation/volatility3
- Volatility CheatSheet (basics): https://blog.onfvp.com/post/volatility-cheatsheet/
- HackTricks memory dump analysis: https://book.hacktricks.wiki/en/forensics/basic-forensic-methodology/memory-dump-analysis/index.html
- SANS memory forensics poster: https://www.sans.org/posters/memory-forensics-cheat-sheet/
- hashcat example hashes (modes): https://hashcat.net/wiki/doku.php?id=example_hashes

## Source: Salman0x01-ctf-ai-agent-skills/instructions/forensics-dfir/pcap-network-forensics.md

---
name: pcap-network-forensics
category: forensics-dfir
triggers: ["pcap", "pcapng", "wireshark", "tshark", "network capture", "follow stream", "extract files pcap", "DNS exfiltration", "C2 beaconing", "TLS keylog", "SSLKEYLOGFILE", "HTTP credentials", "FTP", "zeek", "network forensics"]
tools: ["wireshark", "tshark", "capinfos", "editcap", "mergecap", "zeek", "NetworkMiner", "tcpflow", "foremost", "scapy", "dnscat2-decode", "aircrack-ng"]
priority: high
description: Dissect a packet capture - filter to the relevant flows, follow and reassemble streams, carve transferred files and credentials, decrypt TLS, and detect exfiltration and C2 beaconing.
---

# PCAP / Network Forensics

## Trigger context

Artifact is a `.pcap`/`.pcapng`/`.cap` (confirmed by magic `D4C3B2A1`/`A1B2C3D4`
for pcap, `0A0D0D0A` for pcapng). Asks: "what was exfiltrated", "recover the
transferred file", "find the password", "what is the C2 server", "decode the DNS
tunnel", "crack the Wi-Fi handshake", "read the HTTP/FTP session". Wireshark GUI
for exploration; `tshark`/`zeek` for scripted extraction and large captures.

## Objective

Reconstruct the conversation on the wire: which hosts talked, over what
protocols, what data (files, creds, commands, flags) moved, and whether the
traffic shows exfiltration or command-and-control - then extract the specific
payload the challenge wants.

## Methodology (decision tree)

```
1. OVERVIEW     capinfos (size/time/count); Wireshark Statistics >
                Protocol Hierarchy, Conversations, Endpoints.
2. SCOPE        pick the loud/odd flow (rare port, biggest talker, beacon cadence).
3. PROTOCOL BRANCH
     HTTP  -> objects/creds/user-agents      DNS  -> tunneling/exfil
     FTP   -> USER/PASS + data channel        SMB  -> file transfer, auth
     TLS   -> need keylog to decrypt          ICMP -> covert channel
     SMTP/IMAP -> emails+attachments          Kerberos/NTLM -> hash capture
     802.11 -> WPA handshake crack
4. FOLLOW       Follow TCP/UDP/HTTP Stream on the chosen flow; read both sides.
5. EXTRACT      Export Objects / --export-objects / tcpflow / foremost carve.
6. CREDS        grep streams for USER/PASS, Authorization, POST bodies; NTLM/Kerb.
7. DECRYPT      load SSLKEYLOGFILE for TLS; WPA PSK for 802.11.
8. DETECT       beaconing (regular intervals, fixed size), DNS/ICMP exfil volume.
9. ANSWER       decode/carve the payload; defang and report IOCs.
```

## Commands & payloads

```bash
PCAP=capture.pcapng

# --- 1. Overview -------------------------------------------------------------
capinfos $PCAP                                   # counts, duration, throughput
tshark -r $PCAP -q -z io,phs                     # protocol hierarchy
tshark -r $PCAP -q -z conv,tcp                   # top TCP conversations
tshark -r $PCAP -q -z endpoints,ip

# --- 2/3. Display-filter recon ----------------------------------------------
tshark -r $PCAP -Y http.request -T fields -e ip.dst -e http.host -e http.request.uri
tshark -r $PCAP -Y 'http.request.method=="POST"' -T fields -e http.host -e http.file_data
tshark -r $PCAP -Y dns -T fields -e dns.qry.name | sort | uniq -c | sort -rn | head
tshark -r $PCAP -Y ftp -T fields -e ftp.request.command -e ftp.request.arg
tshark -r $PCAP -Y 'ftp.request.command=="USER" or ftp.request.command=="PASS"' \
       -T fields -e ftp.request.arg
tshark -r $PCAP -Y 'tcp.flags.syn==1 && tcp.flags.ack==0' -T fields -e tcp.dstport | sort -u

# --- 4. Follow a stream ------------------------------------------------------
tshark -r $PCAP -q -z follow,tcp,ascii,0          # stream index 0 both directions
tshark -r $PCAP -Y 'tcp.stream==5' -T fields -e data -e text
# GUI: right-click packet > Follow > TCP/HTTP Stream; switch ASCII/Hex/Raw.

# --- 5. Extract transferred files -------------------------------------------
tshark -r $PCAP --export-objects http,./http_out    # also: smb,tftp,imf,dicom
tshark -r $PCAP --export-objects smb,./smb_out
tcpflow -r $PCAP -o ./flows                          # every stream to a file
# raw carve when protocol reassembly fails:
tshark -r $PCAP -Y 'tcp.stream==5' -T fields -e data | tr -d '\n' | xxd -r -p > blob.bin
foremost -i blob.bin -o carved

# --- 6. Credentials ----------------------------------------------------------
tshark -r $PCAP -Y http.authorization -T fields -e http.authorization   # Basic base64
tshark -r $PCAP -Y 'http.request.method=="POST"' -T fields -e http.file_data \
  | grep -iE 'user|pass|login|token'
# NTLMv2 / Kerberos: extract with NetworkMiner or the Wireshark auth fields,
# then crack: hashcat -m 5600 ntlmv2.txt rockyou.txt ; -m 13100 (kerberoast)

# --- 7. Decrypt TLS (needs the session keys) --------------------------------
# If you have the browser/app SSLKEYLOGFILE (premaster/secret log):
tshark -r $PCAP -o tls.keylog_file:keys.log -Y http2 -T fields -e http2.data.data
# GUI: Preferences > Protocols > TLS > (Pre)-Master-Secret log filename = keys.log
# RSA private key (only for non-PFS ciphers): TLS > RSA keys list.

# --- 8. Detect exfil / C2 ----------------------------------------------------
# Beaconing: constant inter-arrival + constant payload size to one dst.
tshark -r $PCAP -Y 'ip.dst==203.0.113.9' -T fields -e frame.time_delta_displayed -e frame.len
# DNS tunneling: many long/high-entropy subdomains to one authoritative server.
tshark -r $PCAP -Y dns -T fields -e dns.qry.name | awk '{print length,$0}' | sort -rn | head
# ICMP covert channel: unusual/large/consistent ICMP data payloads.
tshark -r $PCAP -Y 'icmp' -T fields -e data.text

# --- Zeek (structured logs for big captures) --------------------------------
zeek -r $PCAP
cat conn.log | zeek-cut id.orig_h id.resp_h id.resp_p proto service duration orig_bytes
cat dns.log http.log files.log        # files.log lists carved transfers + hashes

# --- 802.11 Wi-Fi handshake --------------------------------------------------
tshark -r wifi.pcap -Y eapol            # confirm 4-way handshake present
aircrack-ng -w rockyou.txt wifi.pcap    # crack the WPA/WPA2 PSK
# then decrypt: Wireshark > IEEE 802.11 > Decryption keys (wpa-pwd: pass:SSID)
```

## Branching logic

- **Protocol Hierarchy dominated by TLS** → you cannot read payloads without keys.
  Hunt for an SSLKEYLOGFILE in the challenge files/memory image; else pivot to
  metadata (SNI, JA3, cert CN, timing) for the answer.
- **Loud HTTP** → Export Objects first; then follow the POSTs for creds/flags.
- **FTP** → creds are cleartext on the control channel; the file is on the
  ephemeral data channel - follow that stream / carve it.
- **DNS with long random subdomains** → tunneling; concatenate and base32/base64
  or hex-decode the labels; try `dnscat2`/`iodine` decoders.
- **One host, regular tiny bursts** → C2 beacon; identify the dst as the C2 IOC,
  decode the beacon body (often base64/XOR/gzip).
- **SMB/SMB2 with writes** → Export Objects smb; reassemble the transferred file.
- **EAPOL present** → Wi-Fi crack branch (aircrack-ng), then decrypt and re-scope.

## Common pitfalls

- Filtering on ports instead of protocols - services run on odd ports; use the
  dissector (`Y http`), or "Decode As" in the GUI.
- Confusing capture filter (BPF, at capture time) with display filter (Wireshark
  syntax, post-hoc) - `tshark -f` vs `-Y`.
- Reading only one side of a stream; follow shows both, colour-coded.
- Assuming TLS is crackable without keys - PFS ciphers defeat an RSA key alone.
- Missing UTF-16/gzip/chunked encoding - decode HTTP `Content-Encoding` before
  grepping payloads.
- Ignoring `files.log` from Zeek, which already hashes every carved transfer.
- Defang IOCs in the report (`hxxp`, `1.2.3[.]4`) to avoid accidental clicks.

## Proof / verification

- For an extracted file: hash it, confirm magic, and re-run `forensics-triage.md`.
- For creds: show the exact packet/stream and decode (base64 → plaintext) inline.
- For C2/exfil: cite the dst IP/domain, the cadence or byte volume, and the
  decoded beacon content.
- Note the stream index and display filter used so any claim is reproducible.

## Cross-references

- `forensics-triage.md` - carve/identify files pulled out of the capture.
- `soc-alert-triage.md` - reputation-check extracted IPs/domains/hashes.
- `threat-hunting-detection.md` - turn a beacon pattern into a detection.
- `log-analysis-sherlock.md` - correlate network flows with host logs.

## Credible sources

- Wireshark User's Guide: https://www.wireshark.org/docs/wsug_html_chunked/
- Wireshark display filter reference: https://www.wireshark.org/docs/dfref/
- tshark manual: https://www.wireshark.org/docs/man-pages/tshark.html
- Unit 42 "Exporting Objects from a Pcap" tutorial: https://unit42.paloaltonetworks.com/using-wireshark-exporting-objects-from-a-pcap/
- Zeek documentation: https://docs.zeek.org/en/master/
- Wireshark TLS decryption wiki: https://wiki.wireshark.org/TLS
- HackTricks pcap inspection: https://book.hacktricks.wiki/en/generic-methodologies-and-resources/pentesting-network/pcap-inspection/index.html
- NetworkMiner: https://www.netresec.com/?page=NetworkMiner

... [additional sources omitted from this playbook; see skills/PROVENANCE.md]
