use clap::{Parser, Subcommand};
use std::path::PathBuf;

#[derive(Debug, Parser)]
#[command(
    name = "fbs",
    version,
    about = "Upload files to FBS and print shareable links"
)]
struct Cli {
    #[command(subcommand)]
    command: Command,
}

#[derive(Debug, Subcommand)]
enum Command {
    /// Authenticate this machine with an FBS admin Bearer token.
    Login {
        /// FBS server URL. Prompted when omitted.
        #[arg(long)]
        server: Option<String>,

        /// FBS Bearer token. Prompted without echo when omitted.
        #[arg(long)]
        token: Option<String>,
    },

    /// Upload a file and print its share link.
    Upload {
        /// File to upload.
        file: PathBuf,

        /// Destination bucket. Created automatically when missing.
        #[arg(long, default_value = "uploads")]
        bucket: String,

        /// Object key. Defaults to the file name.
        #[arg(long)]
        key: Option<String>,

        /// Share link lifetime in seconds.
        #[arg(long, default_value_t = 3600)]
        expires: u64,

        /// Create a share link that never expires.
        #[arg(long, conflicts_with = "expires")]
        permanent: bool,

        /// Optional custom alias for the share link (/s/<alias>).
        #[arg(long)]
        alias: Option<String>,

        /// Override the detected content type.
        #[arg(long)]
        content_type: Option<String>,

        /// Set the object Cache-Control header.
        #[arg(long)]
        cache_control: Option<String>,

        /// Set the object Content-Encoding header.
        #[arg(long)]
        content_encoding: Option<String>,

        /// Set the object Content-Disposition header.
        #[arg(long)]
        content_disposition: Option<String>,

        /// Set the object Content-Language header.
        #[arg(long)]
        content_language: Option<String>,

        /// Set custom object metadata as KEY=VALUE (repeatable).
        #[arg(long = "meta", value_name = "KEY=VALUE")]
        meta: Vec<String>,

        /// Set S3 object tags as KEY=VALUE (repeatable, up to 10 tags).
        #[arg(long = "tag", value_name = "KEY=VALUE")]
        tag: Vec<String>,

        /// Server-side encryption algorithm (AES256).
        #[arg(long = "sse", value_name = "ALGORITHM")]
        sse: Option<String>,

        /// Emit structured JSON instead of only the URL.
        #[arg(long)]
        json: bool,
    },

    /// List objects with upload time, size, and content type.
    List {
        /// Bucket to list.
        #[arg(default_value = "uploads")]
        bucket: String,

        /// Only include keys beginning with this prefix.
        #[arg(long)]
        prefix: Option<String>,

        /// Emit structured JSON.
        #[arg(long)]
        json: bool,
    },

    /// Create a share link for an existing object.
    Link {
        /// Object key.
        key: String,

        /// Bucket containing the object.
        #[arg(long, default_value = "uploads")]
        bucket: String,

        /// Share link lifetime in seconds.
        #[arg(long, default_value_t = 3600)]
        expires: u64,

        /// Create a share link that never expires.
        #[arg(long, conflicts_with = "expires")]
        permanent: bool,

        /// Optional custom alias for the share link (/s/<alias>).
        #[arg(long)]
        alias: Option<String>,

        /// Emit structured JSON instead of only the URL.
        #[arg(long)]
        json: bool,
    },

    /// Check the saved credentials against the server.
    Status,

    /// Remove locally saved credentials.
    Logout,
}

fn main() {
    let result = match Cli::parse().command {
        Command::Login { server, token } => fbs_cli::commands::login(server, token),
        Command::Upload {
            file,
            bucket,
            key,
            expires,
            permanent,
            alias,
            content_type,
            cache_control,
            content_encoding,
            content_disposition,
            content_language,
            meta,
            tag,
            sse,
            json,
        } => fbs_cli::commands::upload(fbs_cli::commands::UploadArgs {
            file,
            bucket,
            key,
            expires,
            permanent,
            alias,
            content_type,
            cache_control,
            content_encoding,
            content_disposition,
            content_language,
            meta,
            tag,
            sse,
            json,
        }),
        Command::List {
            bucket,
            prefix,
            json,
        } => fbs_cli::commands::list(bucket, prefix, json),
        Command::Link {
            key,
            bucket,
            expires,
            permanent,
            alias,
            json,
        } => fbs_cli::commands::link(bucket, key, expires, permanent, alias, json),
        Command::Status => fbs_cli::commands::status(),
        Command::Logout => fbs_cli::commands::logout(),
    };

    if let Err(error) = result {
        eprintln!("error: {error:#}");
        std::process::exit(1);
    }
}
