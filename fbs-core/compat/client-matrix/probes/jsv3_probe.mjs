import {
  S3Client,
  CreateBucketCommand,
  PutObjectCommand,
  HeadObjectCommand,
  GetObjectCommand,
  DeleteObjectsCommand,
  DeleteBucketCommand,
} from "@aws-sdk/client-s3";
import { Readable } from "node:stream";

async function streamToBuffer(body) {
  const chunks = [];
  for await (const chunk of body) {
    chunks.push(Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk));
  }
  return Buffer.concat(chunks);
}

async function runMode(label, endpoint, forcePathStyle) {
  const client = new S3Client({
    region: "us-east-1",
    endpoint,
    forcePathStyle,
    credentials: {
      accessKeyId: process.env.CM_ACCESS_KEY,
      secretAccessKey: process.env.CM_SECRET_KEY,
    },
  });

  const bucket = `cm-jsv3-${label}`;
  const payload = Buffer.from(`hello from js sdk v3 (${label}) ` + "x".repeat(4096));

  await client.send(new CreateBucketCommand({ Bucket: bucket }));
  await client.send(
    new PutObjectCommand({
      Bucket: bucket,
      Key: "dir/file.txt",
      Body: Readable.from([payload]),
      ContentLength: payload.length,
      ContentType: "text/plain",
    })
  );
  const head = await client.send(new HeadObjectCommand({ Bucket: bucket, Key: "dir/file.txt" }));
  if (head.ContentLength !== payload.length) {
    throw new Error(`${label}: head length ${head.ContentLength} != ${payload.length}`);
  }
  const got = await client.send(new GetObjectCommand({ Bucket: bucket, Key: "dir/file.txt" }));
  const gotBuf = await streamToBuffer(got.Body);
  if (!gotBuf.equals(payload)) {
    throw new Error(`${label}: body mismatch`);
  }
  await client.send(
    new DeleteObjectsCommand({
      Bucket: bucket,
      Delete: { Objects: [{ Key: "dir/file.txt" }] },
    })
  );
  await client.send(new DeleteBucketCommand({ Bucket: bucket }));
}

await runMode("http-path", process.env.CM_HTTP_ENDPOINT, true);
await runMode("https-path", process.env.CM_HTTPS_ENDPOINT, true);
await runMode("http-vhost", process.env.CM_HTTP_VHOST_ENDPOINT, false);
await runMode("https-vhost", process.env.CM_HTTPS_VHOST_ENDPOINT, false);
console.log("aws-sdk-js-v3: PASS (http/https x path/vhost)");
