"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

import { auth } from "@/lib/api";

export default function HomePage() {
  const router = useRouter();

  useEffect(() => {
    router.replace(auth.getToken() ? "/dashboard" : "/login");
  }, [router]);

  return (
    <div role="status" className="flex min-h-dvh items-center justify-center text-muted-foreground">
      Loading Flagstone…
    </div>
  );
}
