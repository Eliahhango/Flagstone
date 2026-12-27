/** @type {import('next').NextConfig} */
const isExport = process.env.NEXT_EXPORT === "1";

const nextConfig = {
  output: isExport ? "export" : undefined,
  images: { unoptimized: true },
  trailingSlash: true,
  ...(isExport
    ? {}
    : {
        async rewrites() {
          const backend = process.env.FLAGSTONE_API ?? "http://localhost:8791";
          return [{ source: "/api/:path*", destination: `${backend}/api/:path*` }];
        },
      }),
};

export default nextConfig;
