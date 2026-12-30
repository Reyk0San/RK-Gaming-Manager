import { Link } from '@tanstack/react-router';
import { ArrowRight } from 'lucide-react';
import { BrandIcon } from '@/components/ui/brand-icon';
import { Card, CardHeader, CardTitle, CardDescription, CardContent } from '@/components/ui/card';
import { Button } from '@/components/ui/button';

export function NintendoCard() {
  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <BrandIcon
            displayName="Nintendo"
            decorative
            iconUrl="/logos/platforms/nintendo-switch/nintendo-switch-icon-light.svg"
          />
          Nintendo activity
        </CardTitle>
        <CardDescription>
          Manage profiles and import play history from 3DS, Wii U, Switch or Switch 2 using CSV or
          JSON. No Nintendo sign-in required.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <Button asChild variant="outline">
          <Link to="/sync/nintendo">
            Import &amp; view activity <ArrowRight />
          </Link>
        </Button>
      </CardContent>
    </Card>
  );
}
