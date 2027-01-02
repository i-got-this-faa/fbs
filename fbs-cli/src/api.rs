use crate::config::Config;
use anyhow::{Context, Result, anyhow, bail};
use serde::{Deserialize, Serialize};
use std::fs::File;
use std::io::Read;
use std::path::Path;
use std::time::Duration;
use ureq::Agent;
use ureq::http::Response;
use url::Url;

const MAX_SHARE_TTL_SECONDS: u64 = 100 * 365 * 24 * 60 * 60;
const MULTIPART_THRESHOLD_BYTES: u64 = 8 * 1024 * 1024;
const MULTIPART_PART_SIZE_BYTES: usize = 8 * 1024 * 1024;

#[derive(Clone, Debug, Default)]
pub struct ObjectHeaders {
    pub content_type: String,
    pub cache_control: Option<String>,
    pub content_encoding: Option<String>,
    pub content_disposition: Option<String>,
    pub content_language: Option<String>,
    pub user_metadata: Vec<(String, String)>,
    pub tags: Vec<(String, String)>,
    pub sse: Option<String>,
}

pub struct FbsClient {
    base_url: Url,
    auth_header: String,
    agent: Agent,
}

#[derive(Debug, Deserialize, Serialize)]
pub struct ShareLinkResult {
    pub code: String,
    pub url: String,
    pub bucket: String,
    pub key: String,
    pub expires_at: Option<String>,
}

#[derive(Debug, Serialize)]
pub struct ObjectInfo {
    pub key: String,
    pub uploaded_at: String,
    pub size_bytes: u64,
    pub content_type: String,
}

#[derive(Clone, Copy, Debug)]
pub enum LinkLifetime {
    Seconds(u64),
    Permanent,
}

#[derive(Serialize)]
struct CreateShareLinkRequest<'a> {
    bucket: &'a str,
    key: &'a str,
    #[serde(skip_serializing_if = "Option::is_none")]
    alias: Option<&'a str>,
    #[serde(skip_serializing_if = "Option::is_none")]
    expires_in_seconds: Option<u64>,
}

#[derive(Deserialize)]
struct ListObjectsResponse {
    is_truncated: bool,
    #[serde(default)]
    next_cursor: String,
    #[serde(default)]
    objects: Vec<ObjectSummary>,
}

#[derive(Deserialize)]
struct ObjectSummary {
    key: String,
    size: u64,
    content_type: String,
    updated_at: String,
}

#[derive(Deserialize)]
struct ErrorEnvelope {
    error: ErrorDetail,
}

#[derive(Deserialize)]
struct ErrorDetail {
    message: String,
}

impl FbsClient {
    pub fn new(config: &Config) -> Result<Self> {
        let mut base_url = Url::parse(config.server.trim()).context("invalid FBS server URL")?;
        if !matches!(base_url.scheme(), "http" | "https") {
            bail!("FBS server URL must use http or https");
        }
        base_url.set_query(None);
        base_url.set_fragment(None);

        let agent = Agent::config_builder()
            .http_status_as_error(false)
            .timeout_connect(Some(Duration::from_secs(10)))
            .build()
            .into();

        Ok(Self {
            base_url,
            auth_header: format!("Bearer {}", config.token.trim()),
            agent,
        })
    }

    pub fn validate_access(&self) -> Result<()> {
        let url = self.url(&["api", "management", "metrics"])?;
        let response = self
            .agent
            .get(url.as_str())
            .header("Authorization", &self.auth_header)
            .call()
            .context("could not connect to the FBS server")?;

        if response.status().is_success() {
            return Ok(());
        }
        Err(response_error(response, "authentication failed"))
    }

    pub fn upload(
        &self,
        file_path: &Path,
        bucket: &str,
        key: &str,
        content_type: &str,
        lifetime: LinkLifetime,
        alias: Option<&str>,
    ) -> Result<ShareLinkResult> {
        let headers = ObjectHeaders {
            content_type: content_type.to_owned(),
            ..ObjectHeaders::default()
        };
        self.upload_with_headers(file_path, bucket, key, &headers, lifetime, alias)
    }

    pub fn upload_with_headers(
        &self,
        file_path: &Path,
        bucket: &str,
        key: &str,
        headers: &ObjectHeaders,
        lifetime: LinkLifetime,
        alias: Option<&str>,
    ) -> Result<ShareLinkResult> {
        validate_bucket(bucket)?;
        validate_key(key)?;
        if let Some(alias) = alias {
            validate_alias(alias)?;
        }
        let expires = resolve_lifetime(lifetime)?;

        self.ensure_bucket(bucket)?;
        self.put_object(file_path, bucket, key, headers)?;
        self.request_share_link(bucket, key, expires, alias)
    }

    pub fn list_objects(&self, bucket: &str, prefix: Option<&str>) -> Result<Vec<ObjectInfo>> {
        validate_bucket(bucket)?;
        if let Some(prefix) = prefix {
            validate_prefix(prefix)?;
        }

        let mut objects = Vec::new();
        let mut cursor: Option<String> = None;
        loop {
            let page = self.list_objects_page(bucket, prefix, cursor.as_deref())?;
            for item in page.objects {
                objects.push(ObjectInfo {
                    key: item.key,
                    uploaded_at: item.updated_at,
                    size_bytes: item.size,
                    content_type: item.content_type,
                });
            }
            if !page.is_truncated {
                break;
            }
            if page.next_cursor.is_empty() {
                bail!("server returned a truncated listing without a cursor");
            }
            cursor = Some(page.next_cursor);
        }

        Ok(objects)
    }

    pub fn create_link(
        &self,
        bucket: &str,
        key: &str,
        lifetime: LinkLifetime,
        alias: Option<&str>,
    ) -> Result<ShareLinkResult> {
        validate_bucket(bucket)?;
        validate_key(key)?;
        if let Some(alias) = alias {
            validate_alias(alias)?;
        }
        let expires = resolve_lifetime(lifetime)?;
        self.request_share_link(bucket, key, expires, alias)
    }

    fn list_objects_page(
        &self,
        bucket: &str,
        prefix: Option<&str>,
        cursor: Option<&str>,
    ) -> Result<ListObjectsResponse> {
        let mut url = self.url(&["api", "management", "buckets", bucket, "objects"])?;
        {
            let mut query = url.query_pairs_mut();
            query.append_pair("limit", "1000");
            if let Some(prefix) = prefix {
                query.append_pair("prefix", prefix);
            }
            if let Some(cursor) = cursor {
                query.append_pair("cursor", cursor);
            }
        }

        let mut response = self
            .agent
            .get(url.as_str())
            .header("Authorization", &self.auth_header)
            .call()
            .with_context(|| format!("failed to list bucket {bucket}"))?;

        if !response.status().is_success() {
            return Err(response_error(response, "failed to list bucket"));
        }

        response
            .body_mut()
            .read_json()
            .context("server returned an invalid object listing")
    }

    fn ensure_bucket(&self, bucket: &str) -> Result<()> {
        let url = self.url(&[bucket])?;
        let response = self
            .agent
            .head(url.as_str())
            .header("Authorization", &self.auth_header)
            .call()
            .with_context(|| format!("failed to check bucket {bucket}"))?;

        if response.status().is_success() {
            return Ok(());
        }
        if response.status().as_u16() != 404 {
            return Err(response_error(
                response,
                "failed to check destination bucket",
            ));
        }

        let response = self
            .agent
            .put(url.as_str())
            .header("Authorization", &self.auth_header)
            .send_empty()
            .with_context(|| format!("failed to create bucket {bucket}"))?;

        if response.status().is_success() {
            return Ok(());
        }
        Err(response_error(
            response,
            "failed to create destination bucket",
        ))
    }

    fn put_object(
        &self,
        file_path: &Path,
        bucket: &str,
        key: &str,
        headers: &ObjectHeaders,
    ) -> Result<()> {
        let file = File::open(file_path)
            .with_context(|| format!("failed to open {}", file_path.display()))?;
        let length = file
            .metadata()
            .with_context(|| format!("failed to stat {}", file_path.display()))?
            .len();

        if length > MULTIPART_THRESHOLD_BYTES {
            return self.put_object_multipart(file, length, bucket, key, headers);
        }

        let url = self.object_url(bucket, key)?;
        let mut req = self
            .agent
            .put(url.as_str())
            .header("Authorization", &self.auth_header)
            .header("Content-Type", &headers.content_type)
            .header("Content-Length", &length.to_string());
        req = apply_object_headers(req, headers);
        let response = req
            .send(ureq::SendBody::from_owned_reader(file))
            .with_context(|| format!("failed to upload {}", file_path.display()))?;

        if response.status().is_success() {
            return Ok(());
        }
        Err(response_error(response, "upload failed"))
    }

    fn put_object_multipart(
        &self,
        mut file: File,
        length: u64,
        bucket: &str,
        key: &str,
        headers: &ObjectHeaders,
    ) -> Result<()> {
        let part_size = ((length.div_ceil(10_000)) as usize).max(MULTIPART_PART_SIZE_BYTES);
        let mut init_url = self.object_url(bucket, key)?;
        init_url.set_query(Some("uploads"));

        let mut init_req = self
            .agent
            .post(init_url.as_str())
            .header("Authorization", &self.auth_header)
            .header("Content-Type", &headers.content_type);
        init_req = apply_object_headers(init_req, headers);
        let mut init_resp = init_req
            .send_empty()
            .context("failed to initiate multipart upload")?;
        if !init_resp.status().is_success() {
            return Err(response_error(
                init_resp,
                "failed to initiate multipart upload",
            ));
        }
        let init_xml = init_resp
            .body_mut()
            .read_to_string()
            .context("failed to read multipart initiate response")?;
        let upload_id = extract_xml_tag(&init_xml, "UploadId")
            .context("multipart initiate response did not contain UploadId")?;

        let result = self.upload_parts_and_complete(&mut file, bucket, key, &upload_id, part_size);
        if result.is_err() {
            let _ = self.abort_multipart(bucket, key, &upload_id);
        }
        result
    }

    fn upload_parts_and_complete(
        &self,
        file: &mut File,
        bucket: &str,
        key: &str,
        upload_id: &str,
        part_size: usize,
    ) -> Result<()> {
        let mut completed = Vec::new();
        let mut part_number = 1usize;
        let mut buffer = vec![0u8; part_size];

        loop {
            let read_bytes = read_full_chunk(file, &mut buffer)?;
            if read_bytes == 0 {
                break;
            }
            let mut part_url = self.object_url(bucket, key)?;
            {
                let mut q = part_url.query_pairs_mut();
                q.append_pair("partNumber", &part_number.to_string());
                q.append_pair("uploadId", upload_id);
            }
            let resp = self
                .agent
                .put(part_url.as_str())
                .header("Authorization", &self.auth_header)
                .header("Content-Length", &read_bytes.to_string())
                .send(&buffer[..read_bytes])
                .with_context(|| format!("failed to upload multipart part {part_number}"))?;
            if !resp.status().is_success() {
                return Err(response_error(resp, "failed to upload multipart part"));
            }
            let etag = resp
                .headers()
                .get("ETag")
                .and_then(|v| v.to_str().ok())
                .map(str::to_owned)
                .with_context(|| format!("part {part_number} response missing ETag"))?;
            completed.push((part_number, etag));
            part_number += 1;
        }

        let complete_xml = build_complete_multipart_xml(&completed);
        let mut complete_url = self.object_url(bucket, key)?;
        complete_url
            .query_pairs_mut()
            .append_pair("uploadId", upload_id);
        let resp = self
            .agent
            .post(complete_url.as_str())
            .header("Authorization", &self.auth_header)
            .header("Content-Type", "application/xml")
            .send(complete_xml.as_bytes())
            .context("failed to complete multipart upload")?;
        if !resp.status().is_success() {
            return Err(response_error(resp, "failed to complete multipart upload"));
        }
        Ok(())
    }

    fn abort_multipart(&self, bucket: &str, key: &str, upload_id: &str) -> Result<()> {
        let mut abort_url = self.object_url(bucket, key)?;
        abort_url
            .query_pairs_mut()
            .append_pair("uploadId", upload_id);
        let _ = self
            .agent
            .delete(abort_url.as_str())
            .header("Authorization", &self.auth_header)
            .call();
        Ok(())
    }

    fn request_share_link(
        &self,
        bucket: &str,
        key: &str,
        expires_in_seconds: Option<u64>,
        alias: Option<&str>,
    ) -> Result<ShareLinkResult> {
        let url = self.url(&["api", "management", "share-links"])?;
        let payload = CreateShareLinkRequest {
            bucket,
            key,
            alias,
            expires_in_seconds,
        };
        let mut response = self
            .agent
            .post(url.as_str())
            .header("Authorization", &self.auth_header)
            .send_json(&payload)
            .with_context(|| format!("failed to create share link for {bucket}/{key}"))?;

        if !response.status().is_success() {
            return Err(response_error(response, "failed to create share link"));
        }

        response
            .body_mut()
            .read_json()
            .context("server returned an invalid share link response")
    }

    fn object_url(&self, bucket: &str, key: &str) -> Result<Url> {
        let mut segments = vec![bucket];
        segments.extend(key.split('/'));
        self.url(&segments)
    }

    fn url(&self, segments: &[&str]) -> Result<Url> {
        build_url(&self.base_url, segments)
    }
}

fn apply_object_headers<B>(
    mut req: ureq::RequestBuilder<B>,
    headers: &ObjectHeaders,
) -> ureq::RequestBuilder<B> {
    if let Some(ref value) = headers.cache_control {
        req = req.header("Cache-Control", value);
    }
    if let Some(ref value) = headers.content_encoding {
        req = req.header("Content-Encoding", value);
    }
    if let Some(ref value) = headers.content_disposition {
        req = req.header("Content-Disposition", value);
    }
    if let Some(ref value) = headers.content_language {
        req = req.header("Content-Language", value);
    }
    for (k, v) in &headers.user_metadata {
        req = req.header(&format!("x-amz-meta-{k}"), v);
    }
    if !headers.tags.is_empty() {
        req = req.header("x-amz-tagging", &encode_tagging_header(&headers.tags));
    }
    if let Some(ref sse) = headers.sse {
        req = req.header("x-amz-server-side-encryption", sse);
    }
    req
}

fn encode_tagging_header(tags: &[(String, String)]) -> String {
    let mut serializer = url::form_urlencoded::Serializer::new(String::new());
    for (k, v) in tags {
        serializer.append_pair(k, v);
    }
    serializer.finish()
}

fn read_full_chunk(file: &mut File, buf: &mut [u8]) -> Result<usize> {
    let mut filled = 0;
    while filled < buf.len() {
        let n = file
            .read(&mut buf[filled..])
            .context("failed to read upload chunk")?;
        if n == 0 {
            break;
        }
        filled += n;
    }
    Ok(filled)
}

fn extract_xml_tag(xml: &str, tag: &str) -> Option<String> {
    let open = format!("<{tag}>");
    let close = format!("</{tag}>");
    let start = xml.find(&open)? + open.len();
    let end = xml[start..].find(&close)? + start;
    let value = xml[start..end].trim();
    if value.is_empty() {
        None
    } else {
        Some(value.to_owned())
    }
}

fn build_complete_multipart_xml(parts: &[(usize, String)]) -> String {
    let mut out = String::from("<CompleteMultipartUpload>");
    for (num, etag) in parts {
        out.push_str(&format!(
            "<Part><PartNumber>{num}</PartNumber><ETag>{etag}</ETag></Part>"
        ));
    }
    out.push_str("</CompleteMultipartUpload>");
    out
}

fn build_url(base_url: &Url, segments: &[&str]) -> Result<Url> {
    let mut url = base_url.clone();
    url.set_query(None);
    url.set_fragment(None);
    {
        let mut path = url
            .path_segments_mut()
            .map_err(|_| anyhow!("FBS server URL cannot be used as a base URL"))?;
        path.clear();
        path.extend(segments.iter().copied());
    }
    Ok(url)
}

fn validate_bucket(bucket: &str) -> Result<()> {
    let bytes = bucket.as_bytes();
    if !(3..=63).contains(&bytes.len())
        || !bytes.iter().all(|byte| {
            byte.is_ascii_lowercase() || byte.is_ascii_digit() || matches!(byte, b'-' | b'.')
        })
        || !bytes.first().is_some_and(u8::is_ascii_alphanumeric)
        || !bytes.last().is_some_and(u8::is_ascii_alphanumeric)
        || bucket.contains("..")
        || bucket.contains(".-")
        || bucket.contains("-.")
        || bucket == "public"
        || bucket.parse::<std::net::Ipv4Addr>().is_ok()
    {
        bail!("invalid bucket name: {bucket}");
    }
    Ok(())
}

fn validate_key(key: &str) -> Result<()> {
    if key.is_empty()
        || key.len() > 1024
        || key.starts_with('/')
        || key.contains(['\0', '\n', '\r'])
        || key.split('/').any(|segment| matches!(segment, "." | ".."))
    {
        bail!("invalid object key: {key}");
    }
    Ok(())
}

fn validate_prefix(prefix: &str) -> Result<()> {
    if prefix.len() > 1024 || prefix.contains(['\0', '\n', '\r']) {
        bail!("invalid object prefix");
    }
    Ok(())
}

fn validate_alias(alias: &str) -> Result<()> {
    let bytes = alias.as_bytes();
    if !(3..=64).contains(&bytes.len())
        || !bytes[0].is_ascii_alphanumeric()
        || !bytes
            .iter()
            .all(|byte| byte.is_ascii_alphanumeric() || matches!(byte, b'-' | b'_'))
    {
        bail!(
            "invalid alias {alias:?}: must be 3-64 letters, digits, '-' or '_', starting with a letter or digit"
        );
    }
    Ok(())
}

fn resolve_lifetime(lifetime: LinkLifetime) -> Result<Option<u64>> {
    match lifetime {
        LinkLifetime::Permanent => Ok(None),
        LinkLifetime::Seconds(seconds) => {
            if seconds == 0 || seconds > MAX_SHARE_TTL_SECONDS {
                bail!("link lifetime must be between 1 and {MAX_SHARE_TTL_SECONDS} seconds");
            }
            Ok(Some(seconds))
        }
    }
}

fn response_error(mut response: Response<ureq::Body>, fallback: &str) -> anyhow::Error {
    let status = response.status();
    let body = response.body_mut().read_to_string().unwrap_or_default();
    let message = parse_error_message(&body, fallback);
    anyhow!("{message} (HTTP {status})")
}

fn parse_error_message(body: &str, fallback: &str) -> String {
    serde_json::from_str::<ErrorEnvelope>(body)
        .ok()
        .map(|envelope| envelope.error.message)
        .filter(|message| !message.trim().is_empty())
        .unwrap_or_else(|| fallback.to_owned())
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{Read, Write};
    use std::net::TcpListener;
    use std::thread;

    #[test]
    fn object_paths_encode_without_losing_slashes() {
        let base =
            Url::parse("https://storage.example.com/old/path?ignored=yes").expect("base URL");
        let url =
            build_url(&base, &["uploads", "reports", "hello world#.txt"]).expect("object URL");

        assert_eq!(
            url.as_str(),
            "https://storage.example.com/uploads/reports/hello%20world%23.txt"
        );
    }

    #[test]
    fn share_link_payload_omits_optional_fields() {
        let permanent = CreateShareLinkRequest {
            bucket: "uploads",
            key: "a.png",
            alias: None,
            expires_in_seconds: None,
        };
        assert_eq!(
            serde_json::to_string(&permanent).expect("serialize"),
            r#"{"bucket":"uploads","key":"a.png"}"#
        );

        let expiring = CreateShareLinkRequest {
            bucket: "uploads",
            key: "a.png",
            alias: Some("hero"),
            expires_in_seconds: Some(3600),
        };
        assert_eq!(
            serde_json::to_string(&expiring).expect("serialize"),
            r#"{"bucket":"uploads","key":"a.png","alias":"hero","expires_in_seconds":3600}"#
        );
    }

    #[test]
    fn lifetime_validation_accepts_permanent_and_bounded_seconds() {
        assert_eq!(
            resolve_lifetime(LinkLifetime::Permanent).expect("permanent"),
            None
        );
        assert_eq!(
            resolve_lifetime(LinkLifetime::Seconds(3600)).expect("one hour"),
            Some(3600)
        );
        assert!(resolve_lifetime(LinkLifetime::Seconds(0)).is_err());
        assert!(resolve_lifetime(LinkLifetime::Seconds(MAX_SHARE_TTL_SECONDS + 1)).is_err());
    }

    #[test]
    fn invalid_keys_and_buckets_are_rejected() {
        for key in ["", "/abs", "../secret", "dir/../secret", "line\nbreak"] {
            assert!(validate_key(key).is_err(), "expected invalid key: {key:?}");
        }
        assert!(validate_bucket("agent-uploads").is_ok());
        assert!(validate_bucket("public").is_err());
        assert!(validate_bucket("UPPERCASE").is_err());
        assert!(validate_bucket("192.168.1.1").is_err());
        assert!(validate_alias("clip-2026_1").is_ok());
        for bad in ["ab", "-leading", "_leading", "has space", "bad/slash"] {
            assert!(
                validate_alias(bad).is_err(),
                "expected invalid alias: {bad:?}"
            );
        }
    }

    #[test]
    fn management_error_message_is_extracted() {
        assert_eq!(
            parse_error_message(
                r#"{"error":{"code":"not_found","message":"object not found"}}"#,
                "fallback"
            ),
            "object not found"
        );
        assert_eq!(parse_error_message("plain text", "fallback"), "fallback");
    }

    #[test]
    fn multipart_xml_helpers_parse_and_build() {
        let xml = r#"<InitiateMultipartUploadResult><UploadId>up-123</UploadId></InitiateMultipartUploadResult>"#;
        assert_eq!(extract_xml_tag(xml, "UploadId").as_deref(), Some("up-123"));
        assert_eq!(
            build_complete_multipart_xml(&[(1, "\"abc\"".into()), (2, "\"def\"".into())]),
            r#"<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>"abc"</ETag></Part><Part><PartNumber>2</PartNumber><ETag>"def"</ETag></Part></CompleteMultipartUpload>"#
        );
        assert_eq!(
            encode_tagging_header(&[
                ("env".into(), "prod".into()),
                ("team".into(), "a&b c".into())
            ]),
            "env=prod&team=a%26b+c"
        );
    }

    #[test]
    fn list_objects_reads_management_json() {
        let listener = TcpListener::bind("127.0.0.1:0").expect("bind test server");
        let addr = listener.local_addr().expect("local addr");
        let server = thread::spawn(move || {
            let (mut stream, _) = listener.accept().expect("accept");
            let mut buf = [0u8; 2048];
            let _ = stream.read(&mut buf);
            let body = r#"{"bucket":"uploads","prefix":"","delimiter":"","limit":1000,"is_truncated":false,"next_cursor":"","objects":[{"key":"report.pdf","size":42,"etag":"abc","content_type":"application/pdf","created_at":"2026-08-12T12:00:00Z","updated_at":"2026-08-12T12:00:00Z"}],"common_prefixes":[]}"#;
            let response = format!(
                "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
                body.len(),
                body
            );
            stream.write_all(response.as_bytes()).expect("write");
        });

        let client = FbsClient::new(&Config {
            server: format!("http://{addr}"),
            token: "test-token".into(),
        })
        .expect("client");
        let objects = client.list_objects("uploads", None).expect("list objects");
        server.join().expect("server thread");

        assert_eq!(objects.len(), 1);
        assert_eq!(objects[0].key, "report.pdf");
        assert_eq!(objects[0].size_bytes, 42);
        assert_eq!(objects[0].content_type, "application/pdf");
    }
}
