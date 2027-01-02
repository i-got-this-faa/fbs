use crate::api::{FbsClient, LinkLifetime, ObjectHeaders};
use crate::config::{self, Config};
use anyhow::{Context, Result, bail};
use std::io::{self, IsTerminal, Write};
use std::path::PathBuf;

const DEFAULT_SERVER: &str = "http://127.0.0.1:9000";

pub struct UploadArgs {
    pub file: PathBuf,
    pub bucket: String,
    pub key: Option<String>,
    pub expires: u64,
    pub permanent: bool,
    pub alias: Option<String>,
    pub content_type: Option<String>,
    pub cache_control: Option<String>,
    pub content_encoding: Option<String>,
    pub content_disposition: Option<String>,
    pub content_language: Option<String>,
    pub meta: Vec<String>,
    pub tag: Vec<String>,
    pub sse: Option<String>,
    pub json: bool,
}

pub fn login(server: Option<String>, token: Option<String>) -> Result<()> {
    let server = match server {
        Some(server) => server,
        None if io::stdin().is_terminal() => prompt("FBS server", Some(DEFAULT_SERVER))?,
        None => DEFAULT_SERVER.to_owned(),
    };
    let token = match token {
        Some(token) => token,
        None if io::stdin().is_terminal() => {
            rpassword::prompt_password("Bearer token: ").context("failed to read Bearer token")?
        }
        None => bail!("--token is required when login is not running in a terminal"),
    };

    let config = Config {
        server: normalize_server(&server),
        token: token.trim().to_owned(),
    };
    if config.token.is_empty() {
        bail!("Bearer token cannot be empty");
    }

    eprintln!("Checking credentials...");
    FbsClient::new(&config)?.validate_access()?;
    let path = config::save(&config)?;
    eprintln!("Authenticated. Credentials saved to {}", path.display());
    Ok(())
}

pub fn upload(args: UploadArgs) -> Result<()> {
    if !args.file.is_file() {
        bail!("{} is not a file", args.file.display());
    }

    let key = match args.key {
        Some(key) => key,
        None => args
            .file
            .file_name()
            .and_then(|name| name.to_str())
            .map(str::to_owned)
            .context("file name is not valid UTF-8; pass --key explicitly")?,
    };
    let content_type = args.content_type.unwrap_or_else(|| {
        mime_guess::from_path(&args.file)
            .first_or_octet_stream()
            .essence_str()
            .to_owned()
    });

    let user_metadata = parse_meta_pairs(&args.meta)?;
    let tags = parse_tag_pairs(&args.tag)?;
    let sse = parse_sse_algorithm(args.sse.as_deref())?;
    let headers = ObjectHeaders {
        content_type,
        cache_control: args.cache_control,
        content_encoding: args.content_encoding,
        content_disposition: args.content_disposition,
        content_language: args.content_language,
        user_metadata,
        tags,
        sse,
    };

    let config = config::load_with_env()?;
    let client = FbsClient::new(&config)?;
    eprintln!(
        "Uploading {} to {}/{}...",
        args.file.display(),
        args.bucket,
        key
    );
    let lifetime = to_lifetime(args.expires, args.permanent);
    let result = client.upload_with_headers(
        &args.file,
        &args.bucket,
        &key,
        &headers,
        lifetime,
        args.alias.as_deref(),
    )?;

    emit_link(&result, args.json)
}

fn parse_meta_pairs(pairs: &[String]) -> Result<Vec<(String, String)>> {
    let mut out = Vec::with_capacity(pairs.len());
    for entry in pairs {
        let (k, v) = entry
            .split_once('=')
            .with_context(|| format!("invalid --meta {entry:?}: expected KEY=VALUE"))?;
        let key = k.trim().to_ascii_lowercase();
        if key.is_empty()
            || !key
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_'))
        {
            bail!("invalid --meta key {k:?}: use letters, digits, '-' or '_'");
        }
        out.push((key, v.to_owned()));
    }
    Ok(out)
}

fn parse_tag_pairs(pairs: &[String]) -> Result<Vec<(String, String)>> {
    if pairs.len() > 10 {
        bail!("at most 10 --tag entries are allowed per object");
    }
    let mut out = Vec::with_capacity(pairs.len());
    for entry in pairs {
        let (k, v) = entry
            .split_once('=')
            .with_context(|| format!("invalid --tag {entry:?}: expected KEY=VALUE"))?;
        if k.is_empty() || k.len() > 128 || v.len() > 256 {
            bail!("invalid --tag {entry:?}: key must be 1..=128 bytes and value at most 256 bytes");
        }
        if out.iter().any(|(existing, _)| existing == k) {
            bail!("duplicate --tag key {k:?}");
        }
        out.push((k.to_owned(), v.to_owned()));
    }
    Ok(out)
}

fn parse_sse_algorithm(value: Option<&str>) -> Result<Option<String>> {
    let Some(raw) = value else {
        return Ok(None);
    };
    let trimmed = raw.trim();
    if trimmed.eq_ignore_ascii_case("AES256") {
        return Ok(Some("AES256".to_owned()));
    }
    bail!("invalid --sse {raw:?}: only AES256 is supported")
}

pub fn list(bucket: String, prefix: Option<String>, json: bool) -> Result<()> {
    let config = config::load_with_env()?;
    let objects = FbsClient::new(&config)?.list_objects(&bucket, prefix.as_deref())?;

    if json {
        println!(
            "{}",
            serde_json::to_string(&objects).context("failed to encode object listing")?
        );
        return Ok(());
    }

    println!("KEY\tUPLOADED_AT\tSIZE_BYTES\tCONTENT_TYPE");
    for object in objects {
        println!(
            "{}\t{}\t{}\t{}",
            object.key, object.uploaded_at, object.size_bytes, object.content_type
        );
    }
    Ok(())
}

pub fn link(
    bucket: String,
    key: String,
    expires: u64,
    permanent: bool,
    alias: Option<String>,
    json: bool,
) -> Result<()> {
    let config = config::load_with_env()?;
    let lifetime = to_lifetime(expires, permanent);
    let result = FbsClient::new(&config)?.create_link(&bucket, &key, lifetime, alias.as_deref())?;

    emit_link(&result, json)
}

pub fn status() -> Result<()> {
    let config = config::load_with_env()?;
    FbsClient::new(&config)?.validate_access()?;
    println!("Authenticated");
    println!("Server: {}", normalize_server(&config.server));
    Ok(())
}

pub fn logout() -> Result<()> {
    if config::remove()? {
        eprintln!("Removed saved FBS credentials.");
    } else {
        eprintln!("No saved FBS credentials found.");
    }
    Ok(())
}

fn to_lifetime(expires: u64, permanent: bool) -> LinkLifetime {
    if permanent {
        LinkLifetime::Permanent
    } else {
        LinkLifetime::Seconds(expires)
    }
}

fn emit_link(result: &crate::api::ShareLinkResult, json: bool) -> Result<()> {
    if json {
        println!(
            "{}",
            serde_json::to_string(result).context("failed to encode share link result")?
        );
    } else {
        println!("{}", result.url);
    }
    Ok(())
}

fn normalize_server(server: &str) -> String {
    server.trim().trim_end_matches('/').to_owned()
}

fn prompt(label: &str, default: Option<&str>) -> Result<String> {
    match default {
        Some(default) => eprint!("{label} [{default}]: "),
        None => eprint!("{label}: "),
    }
    io::stderr().flush().context("failed to flush prompt")?;

    let mut value = String::new();
    io::stdin()
        .read_line(&mut value)
        .context("failed to read input")?;
    let value = value.trim();
    if value.is_empty() {
        return default.map(str::to_owned).context("value cannot be empty");
    }
    Ok(value.to_owned())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn server_url_is_normalized() {
        assert_eq!(
            normalize_server("  https://storage.example.com///  "),
            "https://storage.example.com"
        );
    }

    #[test]
    fn meta_pairs_validate_keys() {
        let parsed =
            parse_meta_pairs(&["Author=Radhey".into(), "build_id=42".into()]).expect("valid meta");
        assert_eq!(
            parsed,
            vec![
                ("author".into(), "Radhey".into()),
                ("build_id".into(), "42".into()),
            ]
        );
        assert!(parse_meta_pairs(&["missing-equals".into()]).is_err());
        assert!(parse_meta_pairs(&["bad key=val".into()]).is_err());
    }

    #[test]
    fn tag_pairs_validate_limits_and_duplicates() {
        let parsed = parse_tag_pairs(&["env=prod".into(), "team=core ops".into()]).expect("tags");
        assert_eq!(
            parsed,
            vec![
                ("env".into(), "prod".into()),
                ("team".into(), "core ops".into()),
            ]
        );
        assert!(parse_tag_pairs(&["env=1".into(), "env=2".into()]).is_err());
        assert!(parse_tag_pairs(&["=missing-key".into()]).is_err());
    }

    #[test]
    fn sse_algorithm_validates_aes256() {
        assert_eq!(parse_sse_algorithm(None).expect("none"), None);
        assert_eq!(
            parse_sse_algorithm(Some("aes256")).expect("aes256"),
            Some("AES256".into())
        );
        assert!(parse_sse_algorithm(Some("aws:kms")).is_err());
    }
}
