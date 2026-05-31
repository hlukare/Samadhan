/** @type {import('next').NextConfig} */
const nextConfig = {
  // Standalone output lets the Docker image be small + dependency-free at runtime.
  output: "standalone",
  reactStrictMode: true,
};

export default nextConfig;
