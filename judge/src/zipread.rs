use anyhow::{bail, Context, Result};
use flate2::read::DeflateDecoder;
use std::collections::HashMap;
use std::fs::File;
use std::io::{Read, Seek, SeekFrom};
use std::path::{Path, PathBuf};

const EOCD_SIG: u32 = 0x0605_4b50;
const CD_HEADER_SIG: u32 = 0x0201_4b50;
const LOCAL_HEADER_SIG: u32 = 0x0403_4b50;
const MAX_ENTRY_BYTES: usize = 256 * 1024 * 1024;
const MAX_EOCD_SEARCH: u64 = 65_557;

#[derive(Debug, Clone)]
struct ZipEntry {
    compression_method: u16,
    compressed_size: u64,
    uncompressed_size: u64,
    local_header_offset: u64,
}

/// Read-only indexed ZIP archive reader supporting Store (0) and Deflate (8)
/// entries in-process without spawning external `unzip` processes.
#[derive(Debug, Clone)]
pub struct ZipArchive {
    path: PathBuf,
    entries: HashMap<String, ZipEntry>,
}

impl ZipArchive {
    pub fn open(path: &Path) -> Result<Self> {
        let mut file =
            File::open(path).with_context(|| format!("open zip archive {}", path.display()))?;
        let file_len = file.metadata()?.len();
        if file_len < 22 {
            bail!("zip archive too small: {}", path.display());
        }

        let search_len = file_len.min(MAX_EOCD_SEARCH);
        let search_start = file_len - search_len;
        file.seek(SeekFrom::Start(search_start))?;
        let mut tail = vec![0u8; search_len as usize];
        file.read_exact(&mut tail)?;

        let eocd_pos = find_eocd(&tail)
            .with_context(|| format!("zip EOCD not found in {}", path.display()))?;
        let eocd = &tail[eocd_pos..];
        let total_entries = read_u16(eocd, 10) as usize;
        let cd_size = read_u32(eocd, 12) as u64;
        let cd_offset = read_u32(eocd, 16) as u64;

        if cd_offset
            .checked_add(cd_size)
            .is_none_or(|end| end > file_len)
        {
            bail!("invalid central directory bounds in {}", path.display());
        }

        file.seek(SeekFrom::Start(cd_offset))?;
        let mut cd = vec![0u8; cd_size as usize];
        file.read_exact(&mut cd)?;

        let mut entries = HashMap::with_capacity(total_entries);
        let mut pos = 0usize;
        for _ in 0..total_entries {
            if pos + 46 > cd.len() {
                bail!("truncated central directory header in {}", path.display());
            }
            let sig = read_u32(&cd, pos);
            if sig != CD_HEADER_SIG {
                bail!(
                    "bad central directory signature {sig:#x} in {}",
                    path.display()
                );
            }
            let method = read_u16(&cd, pos + 10);
            let comp_size = read_u32(&cd, pos + 20) as u64;
            let uncomp_size = read_u32(&cd, pos + 24) as u64;
            let name_len = read_u16(&cd, pos + 28) as usize;
            let extra_len = read_u16(&cd, pos + 30) as usize;
            let comment_len = read_u16(&cd, pos + 32) as usize;
            let local_offset = read_u32(&cd, pos + 42) as u64;

            let name_start = pos + 46;
            let next_pos = name_start + name_len + extra_len + comment_len;
            if next_pos > cd.len() {
                bail!("truncated central directory entry in {}", path.display());
            }
            let raw_name = String::from_utf8_lossy(&cd[name_start..name_start + name_len]);
            let norm = normalize_entry_name(&raw_name);
            if !norm.is_empty() && !norm.ends_with('/') {
                entries.insert(
                    norm,
                    ZipEntry {
                        compression_method: method,
                        compressed_size: comp_size,
                        uncompressed_size: uncomp_size,
                        local_header_offset: local_offset,
                    },
                );
            }
            pos = next_pos;
        }

        Ok(Self {
            path: path.to_path_buf(),
            entries,
        })
    }

    pub fn contains(&self, name: &str) -> bool {
        self.entries.contains_key(&normalize_entry_name(name))
    }

    pub fn read_entry(&self, name: &str) -> Result<Vec<u8>> {
        let norm = normalize_entry_name(name);
        let entry = self
            .entries
            .get(&norm)
            .with_context(|| format!("zip entry '{}' not found in {}", norm, self.path.display()))?;
        if entry.uncompressed_size as usize > MAX_ENTRY_BYTES {
            bail!(
                "zip entry '{}' exceeds {} byte limit",
                norm,
                MAX_ENTRY_BYTES
            );
        }

        let mut file = File::open(&self.path)
            .with_context(|| format!("open zip archive {}", self.path.display()))?;
        file.seek(SeekFrom::Start(entry.local_header_offset))?;

        let mut lh = [0u8; 30];
        file.read_exact(&mut lh)?;
        let sig = read_u32(&lh, 0);
        if sig != LOCAL_HEADER_SIG {
            bail!("bad local header signature {sig:#x} for '{}'", norm);
        }
        let name_len = read_u16(&lh, 26) as u64;
        let extra_len = read_u16(&lh, 28) as u64;
        file.seek(SeekFrom::Current((name_len + extra_len) as i64))?;

        let comp_len = entry.compressed_size as usize;
        if comp_len > MAX_ENTRY_BYTES {
            bail!("compressed zip entry '{}' exceeds safety limit", norm);
        }
        let mut comp_data = vec![0u8; comp_len];
        file.read_exact(&mut comp_data)?;

        match entry.compression_method {
            0 => Ok(comp_data),
            8 => {
                let mut decoder = DeflateDecoder::new(&comp_data[..]);
                let mut out = Vec::with_capacity(
                    (entry.uncompressed_size as usize).min(1024 * 1024),
                );
                let limit = (MAX_ENTRY_BYTES as u64) + 1;
                decoder
                    .by_ref()
                    .take(limit)
                    .read_to_end(&mut out)
                    .with_context(|| format!("deflate decode '{}'", norm))?;
                if out.len() > MAX_ENTRY_BYTES {
                    bail!(
                        "decompressed zip entry '{}' exceeds {} byte limit",
                        norm,
                        MAX_ENTRY_BYTES
                    );
                }
                Ok(out)
            }
            other => bail!("unsupported zip compression method {} for '{}'", other, norm),
        }
    }
}

fn normalize_entry_name(name: &str) -> String {
    let mut s = name.replace('\\', "/");
    while let Some(stripped) = s.strip_prefix("./") {
        s = stripped.to_string();
    }
    s
}

fn find_eocd(tail: &[u8]) -> Option<usize> {
    if tail.len() < 22 {
        return None;
    }
    let mut i = tail.len() - 22;
    loop {
        if read_u32(tail, i) == EOCD_SIG {
            let comment_len = read_u16(tail, i + 20) as usize;
            if i + 22 + comment_len == tail.len() {
                return Some(i);
            }
        }
        if i == 0 {
            break;
        }
        i -= 1;
    }
    None
}

fn read_u16(buf: &[u8], off: usize) -> u16 {
    u16::from_le_bytes([buf[off], buf[off + 1]])
}

fn read_u32(buf: &[u8], off: usize) -> u32 {
    u32::from_le_bytes([buf[off], buf[off + 1], buf[off + 2], buf[off + 3]])
}

#[cfg(test)]
mod tests {
    use super::*;
    use flate2::write::DeflateEncoder;
    use flate2::Compression;
    use std::io::Write;
    use std::time::{SystemTime, UNIX_EPOCH};

    fn build_test_zip(items: &[(&str, &[u8], bool)]) -> Vec<u8> {
        let mut out = Vec::new();
        let mut cd = Vec::new();

        for (name, data, deflate) in items {
            let local_offset = out.len() as u32;
            let name_bytes = name.as_bytes();
            let (method, payload) = if *deflate {
                let mut enc = DeflateEncoder::new(Vec::new(), Compression::default());
                enc.write_all(data).unwrap();
                (8u16, enc.finish().unwrap())
            } else {
                (0u16, data.to_vec())
            };
            let crc = crc32_simple(data);
            let comp_len = payload.len() as u32;
            let uncomp_len = data.len() as u32;

            // Local file header
            out.extend_from_slice(&LOCAL_HEADER_SIG.to_le_bytes());
            out.extend_from_slice(&20u16.to_le_bytes());
            out.extend_from_slice(&0u16.to_le_bytes());
            out.extend_from_slice(&method.to_le_bytes());
            out.extend_from_slice(&0u16.to_le_bytes());
            out.extend_from_slice(&0u16.to_le_bytes());
            out.extend_from_slice(&crc.to_le_bytes());
            out.extend_from_slice(&comp_len.to_le_bytes());
            out.extend_from_slice(&uncomp_len.to_le_bytes());
            out.extend_from_slice(&(name_bytes.len() as u16).to_le_bytes());
            out.extend_from_slice(&0u16.to_le_bytes());
            out.extend_from_slice(name_bytes);
            out.extend_from_slice(&payload);

            // Central directory header
            cd.extend_from_slice(&CD_HEADER_SIG.to_le_bytes());
            cd.extend_from_slice(&20u16.to_le_bytes());
            cd.extend_from_slice(&20u16.to_le_bytes());
            cd.extend_from_slice(&0u16.to_le_bytes());
            cd.extend_from_slice(&method.to_le_bytes());
            cd.extend_from_slice(&0u16.to_le_bytes());
            cd.extend_from_slice(&0u16.to_le_bytes());
            cd.extend_from_slice(&crc.to_le_bytes());
            cd.extend_from_slice(&comp_len.to_le_bytes());
            cd.extend_from_slice(&uncomp_len.to_le_bytes());
            cd.extend_from_slice(&(name_bytes.len() as u16).to_le_bytes());
            cd.extend_from_slice(&0u16.to_le_bytes());
            cd.extend_from_slice(&0u16.to_le_bytes());
            cd.extend_from_slice(&0u16.to_le_bytes());
            cd.extend_from_slice(&0u16.to_le_bytes());
            cd.extend_from_slice(&0u32.to_le_bytes());
            cd.extend_from_slice(&local_offset.to_le_bytes());
            cd.extend_from_slice(name_bytes);
        }

        let cd_offset = out.len() as u32;
        let cd_size = cd.len() as u32;
        let count = items.len() as u16;
        out.extend_from_slice(&cd);

        // End of central directory
        out.extend_from_slice(&EOCD_SIG.to_le_bytes());
        out.extend_from_slice(&0u16.to_le_bytes());
        out.extend_from_slice(&0u16.to_le_bytes());
        out.extend_from_slice(&count.to_le_bytes());
        out.extend_from_slice(&count.to_le_bytes());
        out.extend_from_slice(&cd_size.to_le_bytes());
        out.extend_from_slice(&cd_offset.to_le_bytes());
        out.extend_from_slice(&0u16.to_le_bytes());
        out
    }

    fn crc32_simple(data: &[u8]) -> u32 {
        let mut crc: u32 = 0xffff_ffff;
        for &b in data {
            crc ^= b as u32;
            for _ in 0..8 {
                if crc & 1 != 0 {
                    crc = (crc >> 1) ^ 0xedb8_8320;
                } else {
                    crc >>= 1;
                }
            }
        }
        !crc
    }

    #[test]
    fn reads_stored_and_deflated_entries() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let path = std::env::temp_dir().join(format!("rust-judge-zip-{}.zip", nanos));
        let repeated = "1234567890\n".repeat(200);
        let bytes = build_test_zip(&[
            ("001/1.in", b"2 3\n", false),
            ("./001/1.out", repeated.as_bytes(), true),
        ]);
        std::fs::write(&path, bytes).unwrap();

        let arc = ZipArchive::open(&path).expect("open zip");
        assert!(arc.contains("001/1.in"));
        assert_eq!(arc.read_entry("001\\1.in").unwrap(), b"2 3\n");
        assert_eq!(arc.read_entry("001/1.out").unwrap(), repeated.as_bytes());
        assert!(arc.read_entry("missing.in").is_err());

        let _ = std::fs::remove_file(&path);
    }
}
