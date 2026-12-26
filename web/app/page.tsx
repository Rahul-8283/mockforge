import { ScrollReel } from "@/components/landing/ScrollReel";
import { HeroSection } from "@/components/landing/HeroSection";
import { EcosystemBar } from "@/components/landing/EcosystemBar";
import { ProblemSolution } from "@/components/landing/ProblemSolution";
import { ArchitectureFlow } from "@/components/landing/ArchitectureFlow";
import { TuiShowcase } from "@/components/landing/TuiShowcase";
import { FeatureGrid } from "@/components/landing/FeatureGrid";
import { BenchmarkSection } from "@/components/landing/BenchmarkSection";
import { FinalCta } from "@/components/landing/FinalCta";

export default function Home() {
  return (
    <>
      <HeroSection />
      <ScrollReel />
      <EcosystemBar />
      <ArchitectureFlow />
      <FeatureGrid />
      <TuiShowcase />
      <BenchmarkSection />
      <ProblemSolution />
      <FinalCta />
    </>
  );
}
